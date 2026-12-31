package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/provider"
)

// stopGrace is how long the provider waits for open requests when it is
// asked to stop. A test shortens it.
var stopGrace = 5 * time.Second

// providerPort is where the provider listens, and where the commands look for
// it, when nothing else is set.
const providerPort = "8080"

// serveProvider runs the mock provider until ctx ends.
func serveProvider(ctx context.Context, getenv func(string) string, out io.Writer) error {
	url := getenv("PROVIDER_DATABASE_URL")
	if url == "" {
		return errors.New("PROVIDER_DATABASE_URL is not set")
	}
	cfg, err := providerConfig(getenv)
	if err != nil {
		return err
	}
	if err := provider.EnsureDatabase(ctx, url); err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return fmt.Errorf("connect to the provider's database: %w", err)
	}
	defer pool.Close()
	if err := provider.CreateSchema(ctx, pool); err != nil {
		return err
	}
	server := provider.New(pool, cfg)
	if err := server.Load(ctx); err != nil {
		return err
	}

	addr := getenv("PROVIDER_ADDR")
	if addr == "" {
		addr = ":" + providerPort
	}
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	if _, err := fmt.Fprintf(out, "provider: listening on %s\n", listener.Addr()); err != nil {
		return err
	}

	web := &http.Server{Handler: server, ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		// Requests that are being answered get a moment to finish. What is
		// still open after it is cut off: an answer that takes longer, or a
		// connection on which no request has come yet, which the server
		// would otherwise wait for. Being asked to stop is not a failure.
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopGrace)
		defer cancel()
		if err := web.Shutdown(stopCtx); err != nil {
			_ = web.Close()
		}
	}()
	if err := web.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	<-stopped
	return nil
}

// providerConfig reads what is set on the mock from the environment. Nothing
// has to be set: the defaults are the provider of the brief with a few faults.
func providerConfig(getenv func(string) string) (provider.Config, error) {
	cfg := provider.DefaultConfig()
	switch faults := getenv("PROVIDER_FAULTS"); faults {
	case "", "on":
	case "off":
		// No injected fault and no delay. The limit and the commands stay,
		// and so does how long a slow answer takes, for when a rate below
		// switches the slow answers back on.
		cfg = provider.Config{Limit: cfg.Limit, RetryAfter: cfg.RetryAfter, SlowDelay: cfg.SlowDelay}
	default:
		return cfg, fmt.Errorf("PROVIDER_FAULTS is %q, want on or off", faults)
	}
	rates := []struct {
		name string
		rate *float64
	}{
		{"PROVIDER_RETRYABLE_RATE", &cfg.RetryableRate},
		{"PROVIDER_PERMANENT_RATE", &cfg.PermanentRate},
		{"PROVIDER_THROTTLE_RATE", &cfg.ThrottleRate},
		{"PROVIDER_LOST_RATE", &cfg.LostRate},
		{"PROVIDER_SLOW_RATE", &cfg.SlowRate},
	}
	for _, r := range rates {
		text := getenv(r.name)
		if text == "" {
			continue
		}
		rate, err := strconv.ParseFloat(text, 64)
		// Written this way round because "NaN" is a number to ParseFloat, and
		// every comparison with it is false.
		if err != nil || !(rate >= 0 && rate <= 1) {
			return cfg, fmt.Errorf("%s is %q, want a number from 0 to 1", r.name, text)
		}
		*r.rate = rate
	}
	// One roll of the dice is compared with these three, one after the
	// other. Together above 1, the last of them would never be reached.
	if sum := cfg.ThrottleRate + cfg.RetryableRate + cfg.PermanentRate; sum > 1 {
		return cfg, fmt.Errorf("PROVIDER_THROTTLE_RATE, PROVIDER_RETRYABLE_RATE and PROVIDER_PERMANENT_RATE add up to %v, want at most 1", sum)
	}
	switch form := getenv("PROVIDER_RETRY_AFTER"); form {
	case "":
	case provider.RetryAfterSeconds, provider.RetryAfterDate, provider.RetryAfterMixed:
		cfg.RetryAfter = form
	default:
		return cfg, fmt.Errorf("PROVIDER_RETRY_AFTER is %q, want seconds, date or mixed", form)
	}
	return cfg, nil
}

// providerURL is where the commands find the provider. Inside its own
// container, where `make outage` runs them, that is this machine.
func providerURL(getenv func(string) string) string {
	if url := getenv("PROVIDER_URL"); url != "" {
		return strings.TrimRight(url, "/")
	}
	return "http://127.0.0.1:" + providerPort
}

// providerHealth fails unless the provider answers. The image has no shell,
// so the healthcheck of the container is the binary itself.
func providerHealth(ctx context.Context, getenv func(string) string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, providerURL(getenv)+"/healthz", nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("the provider does not answer: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the provider answers %d", response.StatusCode)
	}
	return nil
}

// providerControl switches an outage or a throttle on for some seconds, or
// off with zero seconds.
func providerControl(ctx context.Context, getenv func(string) string, out io.Writer, what string, args []string) error {
	if len(args) != 2 {
		return errUsage
	}
	channel := args[0]
	seconds, err := strconv.Atoi(args[1])
	if err != nil || seconds < 0 {
		return errUsage
	}
	switch channel {
	case provider.SMS, provider.Email:
	case "all":
		channel = ""
	default:
		return errUsage
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body := fmt.Sprintf(`{"channel": %q, "seconds": %d}`, channel, seconds)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, providerURL(getenv)+"/control/"+what, strings.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("the provider does not answer: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("the provider answers %d to the %s command", response.StatusCode, what)
	}
	_, err = fmt.Fprintf(out, "%s: %s for %d seconds\n", what, args[0], seconds)
	return err
}
