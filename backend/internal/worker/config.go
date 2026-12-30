package worker

import (
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"time"

	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/sender"
)

// Config is what can be set on a worker.
type Config struct {
	// Calls a second, for the queue of first attempts and for the queue of
	// repeats of one channel. Together they stay under what the provider
	// takes in a second, with room for calls that come out together after
	// the database held them up.
	SendRate, RetryRate float64
	// How many messages of one queue are in work at the same time. The
	// broker hands out no more than this before one is acknowledged.
	SendHandlers, RetryHandlers int
	// Hold is how long a consumer makes no call after its first message. It
	// may just have taken the queue over, and calls of the worker before it
	// may still be on their way.
	Hold time.Duration
	// MinLease is how much of a lease has to be left for a call: the time of
	// the longest call and a moment to write its result.
	MinLease time.Duration
	// Grace is how long the calls that are on their way get to write their
	// results when the worker stops.
	Grace time.Duration
	// Pause is the wait after a failure of the database.
	Pause time.Duration
	// Write is how long one try to write to the database may take, the claim
	// and the result of a call. A database that does not answer, or a row
	// that somebody else holds, must not keep a handler for ever.
	Write time.Duration
	// Backoff is the wait before a repeat.
	Backoff delivery.Backoff
}

// DefaultConfig has the numbers of the plan: 65 and 20 calls a second for a
// provider that takes 100, twenty and ten messages in work, and repeats after
// 2, 4, 8, 16 and 32 seconds, half of each wait random.
func DefaultConfig() Config {
	return Config{
		SendRate:      65,
		RetryRate:     20,
		SendHandlers:  20,
		RetryHandlers: 10,
		Hold:          time.Second,
		MinLease:      sender.Timeout + time.Second,
		Grace:         6 * time.Second,
		Pause:         time.Second,
		Write:         5 * time.Second,
		Backoff:       delivery.Backoff{Unit: time.Second, Random: mathrand.Float64},
	}
}

func (cfg Config) check() error {
	switch {
	case !(cfg.SendRate > 0) || !(cfg.RetryRate > 0):
		return fmt.Errorf("a worker with %v and %v calls a second", cfg.SendRate, cfg.RetryRate)
	case cfg.SendHandlers < 1 || cfg.RetryHandlers < 1:
		return fmt.Errorf("a worker with %d and %d messages in work", cfg.SendHandlers, cfg.RetryHandlers)
	case cfg.Hold < 0 || cfg.MinLease < 0 || cfg.Grace < 0 || cfg.Pause <= 0 || cfg.Write <= 0:
		return fmt.Errorf("a worker with a hold of %v, a least lease of %v, a grace of %v, a pause of %v and %v for a write", cfg.Hold, cfg.MinLease, cfg.Grace, cfg.Pause, cfg.Write)
	case cfg.Backoff.Unit <= 0 || cfg.Backoff.Random == nil:
		return errors.New("a worker without a wait before a repeat")
	}
	return nil
}
