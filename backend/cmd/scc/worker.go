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

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/sender"
	"github.com/rboner/i-SCC/backend/internal/sweeper"
	"github.com/rboner/i-SCC/backend/internal/worker"
)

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
	need := func(name string) (string, error) {
		if value := getenv(name); value != "" {
			return value, nil
		}
		return "", fmt.Errorf("%s is not set", name)
	}
	databaseURL, err := need("DATABASE_URL")
	if err != nil {
		return err
	}
	amqpURL, err := need("AMQP_URL")
	if err != nil {
		return err
	}
	providerAt, err := need("PROVIDER_URL")
	if err != nil {
		return err
	}

	addr := getenv("WORKER_ADDR")
	if addr == "" {
		addr = ":8081"
	}

	pool, err := pgxpool.New(ctx, databaseURL)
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
	consuming, err := broker.Dial(amqpURL)
	if err != nil {
		return fmt.Errorf("connect to the broker: %w", err)
	}
	defer within(closeWait, func() { _ = consuming.Close() })
	publishing, err := broker.Dial(amqpURL)
	if err != nil {
		return fmt.Errorf("connect to the broker: %w", err)
	}
	defer within(closeWait, func() { _ = publishing.Close() })

	// Every process that uses the broker declares the queues when it starts.
	setup, err := consuming.Channel()
	if err != nil {
		return fmt.Errorf("open an AMQP channel: %w", err)
	}
	if err := broker.Declare(setup); err != nil {
		return err
	}
	if err := setup.Close(); err != nil {
		return fmt.Errorf("close the AMQP channel of the declaration: %w", err)
	}

	client, err := sender.New(providerAt, sender.Timeout, log)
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

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	ended := make(chan error, 4)
	go func() {
		depths := func(ctx context.Context) (map[string]int, error) { return deadLetters(ctx, amqpURL) }
		ended <- serve(ctx, out, "worker", addr, workerServer(consumers, depths, log))
	}()
	go func() {
		sweeper.Sweeper{DB: pool, Backoff: cfg.Backoff, Log: log}.Run(ctx)
		ended <- nil
	}()
	go func() {
		if err := outbox.Run(ctx, pool, relay.Idle, log); err != nil {
			ended <- fmt.Errorf("the relay: %w", err)
			return
		}
		ended <- nil
	}()
	go func() {
		if err := consumers.Run(ctx); err != nil {
			ended <- fmt.Errorf("the consumers: %w", err)
			return
		}
		ended <- nil
	}()
	log.Info("the worker runs", "send_rate", cfg.SendRate, "retry_rate", cfg.RetryRate)

	// Until the worker is told to stop, or one of its parts ends by itself.
	var first error
	running := 4
	select {
	case first = <-ended:
		running--
	case <-ctx.Done():
	}
	stop()
	// From that moment every part has the time the calls on their way
	// get, and a little more. One that is still not back then is left
	// behind: a relay in a write to a broker that does not read, consumers
	// that wait for the broker's answer to their cancelling.
	deadline := time.After(cfg.Grace + 2*time.Second)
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
			return cfg, fmt.Errorf("%s is %q, want calls a second, more than 0", name, text)
		}
		*rate = value
	}
	return cfg, nil
}
