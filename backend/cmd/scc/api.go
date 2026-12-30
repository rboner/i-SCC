package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/api"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/store"
)

// serveAPI runs the HTTP API until ctx ends. It writes to PostgreSQL only:
// an approval writes rows and their messages, and the workers carry them on.
// It talks to the broker for one thing, the queues, which it declares when
// it starts and again whenever it is asked whether it is ready.
func serveAPI(ctx context.Context, getenv func(string) string, out io.Writer) error {
	log := slog.New(slog.NewTextHandler(out, nil))
	databaseURL := getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is not set")
	}
	amqpURL := getenv("AMQP_URL")
	if amqpURL == "" {
		return errors.New("AMQP_URL is not set")
	}
	addr := getenv("API_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("the address of the database: %w", err)
	}
	defer within(closeWait, pool.Close)

	// Ready means: the database has the schema of this build, and the broker
	// has the queues. Declaring them again catches a queue whose arguments
	// are not the designed ones, and puts back a binding that is missing.
	ready := func(ctx context.Context) error {
		if err := store.Current(ctx, pool); err != nil {
			return fmt.Errorf("the database: %w", err)
		}
		if err := declareQueues(ctx, amqpURL); err != nil {
			return fmt.Errorf("the broker: %w", err)
		}
		return nil
	}
	// Not ready at the start is a reason not to start: compose runs the
	// migrations before this, and starts the API again when it ends.
	starting, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = ready(starting)
	cancel()
	if err != nil {
		return err
	}
	// The names the API is reached under, next to localhost, when it has any.
	var hosts []string
	if names := getenv("API_HOSTS"); names != "" {
		hosts = strings.Split(names, ",")
	}
	return serve(ctx, out, "api", addr, api.New(pool, ready, log, hosts...))
}

// declareQueues declares the exchanges and queues on a connection of its
// own, which it closes again. It gives up when the context ends.
func declareQueues(ctx context.Context, amqpURL string) error {
	done := make(chan error, 1)
	go func() {
		conn, err := broker.Dial(amqpURL)
		if err != nil {
			done <- fmt.Errorf("connect: %w", err)
			return
		}
		defer within(closeWait, func() { _ = conn.Close() })
		ch, err := conn.Channel()
		if err != nil {
			done <- fmt.Errorf("open an AMQP channel: %w", err)
			return
		}
		done <- broker.Declare(ch)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("no answer in time: %w", ctx.Err())
	}
}

// apiHealth fails unless the API says that it is ready. The image has no
// shell, so the healthcheck of the container is the binary itself.
func apiHealth(ctx context.Context, getenv func(string) string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	at := getenv("API_URL")
	if at == "" {
		at = "http://127.0.0.1:8080"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(at, "/")+"/readyz", nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("the API does not answer: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		said, _ := io.ReadAll(io.LimitReader(response.Body, 500))
		return fmt.Errorf("the API is not ready: status %d: %s", response.StatusCode, strings.TrimSpace(string(said)))
	}
	return nil
}
