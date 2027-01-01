// Package sweeper runs the two rules that no message triggers: an attempt
// whose worker is gone is ended, and a campaign without an open row is
// completed. Every worker process runs one. Both rules can run at the same
// moment in two processes, and again at any time.
package sweeper

import (
	"context"
	"log/slog"
	"time"

	"github.com/rboner/i-SCC/backend/internal/delivery"
)

const (
	// Every is how long a sweeper waits between two rounds.
	Every = 2 * time.Second
	// Limit is how long one step of a round may take. A database that has
	// stopped answering must not keep a sweeper for ever.
	Limit = 10 * time.Second
)

// Sweeper is what a sweeper needs.
type Sweeper struct {
	// DB is a pool: a connection that is lost does not come back.
	DB      delivery.DB
	Backoff delivery.Backoff
	Log     *slog.Logger
	// Every and Now may be left out.
	Every time.Duration
	Now   func() time.Time
}

// Run sweeps until the context ends. An error is logged and tried again in
// the next round: the rows wait where they are.
func (s Sweeper) Run(ctx context.Context) {
	if s.Every == 0 {
		s.Every = Every
	}
	if s.Now == nil {
		s.Now = time.Now
	}
	for {
		s.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.Every):
		}
	}
}

func (s Sweeper) round(ctx context.Context) {
	step := func(what string, do func(context.Context) (int, error)) int {
		limited, cancel := context.WithTimeout(ctx, Limit)
		defer cancel()
		n, err := do(limited)
		if err != nil {
			if ctx.Err() == nil {
				s.Log.Error("the sweeper will try again", "step", what, "error", err)
			}
			return 0
		}
		return n
	}
	// A sweep takes a hundred rows at most, so again until there is none.
	for ctx.Err() == nil {
		n := step("end the attempts whose lease ran out", func(ctx context.Context) (int, error) {
			return delivery.SweepLeases(ctx, s.DB, s.Now(), s.Backoff)
		})
		if n == 0 {
			break
		}
		s.Log.Warn("attempts were ended because their lease ran out", "rows", n)
	}
	if n := step("complete the campaigns", func(ctx context.Context) (int, error) { return delivery.CompleteCampaigns(ctx, s.DB) }); n > 0 {
		s.Log.Info("campaigns are completed", "campaigns", n)
	}
}
