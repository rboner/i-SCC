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
	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/mockclaude"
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
	ask, err := asker(getenv, log)
	if err != nil {
		return err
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
	return serve(ctx, out, "api", addr, api.New(pool, ask, api.Mode{LLM: ask.Mode(), KeySet: getenv("ANTHROPIC_API_KEY") != ""}, ready, log, hosts...))
}

// The two modes of LLM_MODE.
const (
	mockMode = "mock"
	realMode = "real"
)

// llmSettings says who answers the questions for Claude: with which key, at
// which address, and under which name the answers are stored. An empty
// address is the real API, and an empty name is that of the model.
//
// The mode is said and never guessed. A key alone does not make the calls
// real: it may have been set for another program, and each call costs money.
// And a real mode without a key does not become the mock: its answers would
// be taken for those of Claude.
func llmSettings(getenv func(string) string) (key, address, as string, err error) {
	switch mode := getenv("LLM_MODE"); mode {
	case "", mockMode:
		if address = getenv("LLM_MOCK_URL"); address == "" {
			return "", "", "", errors.New("LLM_MODE is mock, and LLM_MOCK_URL is not set")
		}
		return "the-mock-needs-no-key", address, mockMode, nil
	case realMode:
		if key = getenv("ANTHROPIC_API_KEY"); key == "" {
			return "", "", "", errors.New("LLM_MODE is real, and ANTHROPIC_API_KEY is not set")
		}
		return key, "", "", nil
	default:
		return "", "", "", fmt.Errorf("LLM_MODE is %q, want mock or real", mode)
	}
}

// asker returns the model that reads a brief.
func asker(getenv func(string) string, log *slog.Logger) (campaign.Asker, error) {
	ask := campaign.Asker{Config: audience.DefaultConfig(), Log: log}
	if model := getenv("CLAUDE_AUDIENCE_MODEL"); model != "" {
		ask.Config.Model = model
	}
	if effort := getenv("CLAUDE_AUDIENCE_EFFORT"); effort != "" {
		ask.Config.Effort = effort
	}
	key, address, as, err := llmSettings(getenv)
	if err != nil {
		return ask, err
	}
	if ask.As = as; as == "" {
		ask.As = ask.Config.Model
	}
	claude, err := llm.New(key, address)
	if err != nil {
		return ask, err
	}
	ask.Model = claude
	return ask, nil
}

// serveLLMMock runs the stand-in for the Claude API until ctx ends.
func serveLLMMock(ctx context.Context, getenv func(string) string, out io.Writer) error {
	addr := getenv("LLM_MOCK_ADDR")
	if addr == "" {
		addr = ":8090"
	}
	return serve(ctx, out, "llm-mock", addr, mockclaude.Handler(mockclaude.Marketing))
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
