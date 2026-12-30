package worker

import (
	"log/slog"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/sender"
)

func TestAWorkerNeedsItsNumbers(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	for what, change := range map[string]func(*Config){
		"no rate for first attempts": func(c *Config) { c.SendRate = 0 },
		"no rate for repeats":        func(c *Config) { c.RetryRate = -1 },
		"no handler":                 func(c *Config) { c.SendHandlers = 0 },
		"no handler for repeats":     func(c *Config) { c.RetryHandlers = 0 },
		"no pause":                   func(c *Config) { c.Pause = 0 },
		"no time for a write":        func(c *Config) { c.Write = 0 },
		"a hold of less than none":   func(c *Config) { c.Hold = -time.Second },
		"no unit for the wait":       func(c *Config) { c.Backoff.Unit = 0 },
		"no dice for the wait":       func(c *Config) { c.Backoff.Random = nil },
	} {
		cfg := DefaultConfig()
		change(&cfg)
		if _, err := New(nil, nil, nil, cfg, quiet); err == nil {
			t.Errorf("%s: a worker was made", what)
		}
	}
	// Nothing else tells when one of these is lost: a worker without a hold
	// calls next to the one before it, and one without a least lease begins a
	// call that the sweeper then ends.
	if cfg := DefaultConfig(); cfg.Hold != time.Second || cfg.MinLease != sender.Timeout+time.Second || cfg.SendHandlers != 20 || cfg.RetryHandlers != 10 {
		t.Errorf("the worker of the plan holds for %v, wants a lease of %v, and has %d and %d messages in work", cfg.Hold, cfg.MinLease, cfg.SendHandlers, cfg.RetryHandlers)
	}
	if _, err := New(nil, nil, nil, DefaultConfig(), quiet); err != nil {
		t.Errorf("the worker of the plan: %v", err)
	}
}
