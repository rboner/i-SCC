package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/sender"
	"github.com/rboner/i-SCC/backend/internal/sweeper"
	"github.com/rboner/i-SCC/backend/internal/worker"
)

// workerPort is where a worker answers, and where its healthcheck looks for it,
// when nothing else is set.
const workerPort = "8081"

// serveWorker runs the parts of a worker until it is told to stop: the relay,
// which moves the outbox into the broker, the consumers, which call the
// provider, the sweeper, and a small server for its health and its numbers.
// When one of them cannot go on, the others are stopped too, and the command
// ends with the error. Compose starts it again.
func serveWorker(ctx context.Context, getenv func(string) string, out io.Writer) error {
	log := slog.New(slog.NewTextHandler(out, nil))
	cfg, err := workerConfig(getenv)
	if err != nil {
		return err
	}
	at, err := workerPlaces(getenv)
	if err != nil {
		return err
	}

	pool, err := pgxpool.New(ctx, at.database)
	if err != nil {
		return fmt.Errorf("the address of the database: %w", err)
	}
	defer within(closeWait, pool.Close)
	// No message is taken before the database answers.
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("the database does not answer: %w", err)
	}
	// Two connections to the broker: one for the consumers and one for the
	// relay, so that a publish that waits does not hold up an acknowledgement.
	consuming, err := broker.Dial(at.broker)
	if err != nil {
		return fmt.Errorf("connect to the broker: %w", err)
	}
	defer within(closeWait, func() { _ = consuming.Close() })
	publishing, err := broker.Dial(at.broker)
	if err != nil {
		return fmt.Errorf("connect to the broker: %w", err)
	}
	defer within(closeWait, func() { _ = publishing.Close() })
	if err := declareOn(consuming); err != nil {
		return err
	}

	client, err := sender.New(at.provider, sender.Timeout, log)
	if err != nil {
		return err
	}
	consumers, err := worker.New(consuming, pool, client, cfg, log)
	if err != nil {
		return err
	}
	outbox, err := relay.New(publishing, relay.Batch, relay.ConfirmWait)
	if err != nil {
		return err
	}
	log.Info("the worker runs", "send_rate", cfg.SendRate, "retry_rate", cfg.RetryRate)
	// From a stop on, every part has the time the calls on their way get, and a
	// little more.
	return runTogether(ctx, cfg.Grace+2*time.Second, log,
		part{"the relay", func(ctx context.Context) error { return outbox.Run(ctx, pool, relay.Idle, log) }},
		part{"the consumers", consumers.Run},
		part{"the sweeper", func(ctx context.Context) error {
			sweeper.Sweeper{DB: pool, Backoff: cfg.Backoff, Log: log}.Run(ctx)
			return nil
		}},
		part{"the server", func(ctx context.Context) error {
			depths := func(ctx context.Context) (map[string]int, error) { return deadLetters(ctx, at.broker) }
			return serve(ctx, out, "worker", at.listen, workerServer(consumers, depths, log))
		}},
	)
}

// places is where a worker finds what it needs, and where it listens itself.
type places struct{ database, broker, provider, listen string }

func workerPlaces(getenv func(string) string) (at places, err error) {
	if at.database, err = setting(getenv, "DATABASE_URL"); err != nil {
		return at, err
	}
	if at.broker, err = setting(getenv, "AMQP_URL"); err != nil {
		return at, err
	}
	if at.provider, err = setting(getenv, "PROVIDER_URL"); err != nil {
		return at, err
	}
	if at.listen = getenv("WORKER_ADDR"); at.listen == "" {
		at.listen = ":" + workerPort
	}
	return at, nil
}

// declareOn declares the queues, as every process that uses the broker does
// when it starts.
func declareOn(conn *amqp.Connection) error {
	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("open an AMQP channel: %w", err)
	}
	if err := broker.Declare(ch); err != nil {
		return err
	}
	if err := ch.Close(); err != nil {
		return fmt.Errorf("close the AMQP channel of the declaration: %w", err)
	}
	return nil
}

// part is one of the things a worker does at the same time.
type part struct {
	name string
	run  func(context.Context) error
}

// runTogether runs the parts until ctx ends or one of them ends by itself,
// and then stops them all. One that is not back within the grace is left
// behind: a relay in a write to a broker that does not read, consumers that
// wait for the broker's answer to their cancelling.
func runTogether(ctx context.Context, grace time.Duration, log *slog.Logger, parts ...part) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	ended := make(chan error, len(parts))
	for _, p := range parts {
		go func() {
			err := p.run(ctx)
			if err != nil {
				err = fmt.Errorf("%s: %w", p.name, err)
			}
			ended <- err
		}()
	}

	var first error
	running := len(parts)
	select {
	case first = <-ended:
		running--
	case <-ctx.Done():
	}
	stop()
	deadline := time.After(grace)
	for running > 0 {
		select {
		case err := <-ended:
			first = errors.Join(first, err)
			running--
		case <-deadline:
			log.Warn("the worker ends although one of its parts has not stopped")
			return first
		}
	}
	return first
}

// closeWait is how long the worker waits for each of its closes when it ends.
const closeWait = 2 * time.Second

// within runs f and waits for it for at most d. The pool is closed when
// every connection is back, and a write that is stuck does not give its
// connection back; a connection to the broker is closed when the broker has
// answered, and a broker that has stopped reading does not answer. Neither
// may keep a process that has decided to end.
func within(d time.Duration, f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
	}
}

// workerConfig is the worker of the plan, with the two rates from the
// environment when they are set.
func workerConfig(getenv func(string) string) (worker.Config, error) {
	cfg := worker.DefaultConfig()
	for name, rate := range map[string]*float64{
		"WORKER_SEND_RATE":  &cfg.SendRate,
		"WORKER_RETRY_RATE": &cfg.RetryRate,
	} {
		text := getenv(name)
		if text == "" {
			continue
		}
		value, err := strconv.ParseFloat(text, 64)
		// Written this way round because "NaN" is a number to ParseFloat,
		// and every comparison with it is false.
		if err != nil || !(value > 0 && value <= 10000) {
			return cfg, fmt.Errorf("%s is %q, want calls a second, more than 0 and at most 10000", name, text)
		}
		*rate = value
	}
	return cfg, nil
}
