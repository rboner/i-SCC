package worker

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"
)

// limiter lets one caller through per interval. It saves nothing up: after a
// quiet time the next caller goes at once, and the one after it waits a whole
// interval again. A limit that saved up would let a burst through, and the
// provider counts every second on its own.
type limiter struct {
	interval time.Duration
	// hold is how long the very first caller waits, and everybody behind it.
	// A consumer that takes a queue over from another worker must not call
	// in the same second as the calls of the old one that are still on
	// their way.
	hold time.Duration

	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error

	mu      sync.Mutex
	started bool
	next    time.Time // the earliest moment for the next caller
}

// newLimiter returns a limiter for perSecond calls a second.
func newLimiter(perSecond float64, hold time.Duration) (*limiter, error) {
	// An interval of less than a nanosecond, or longer than a Duration holds,
	// would become one that is over at once, and let everybody through.
	interval := float64(time.Second) / perSecond
	if !(interval >= 1 && interval < math.MaxInt64) || hold < 0 {
		return nil, fmt.Errorf("a limit of %v calls a second, held for %v at the start", perSecond, hold)
	}
	return &limiter{
		interval: time.Duration(interval),
		hold:     hold,
		now:      time.Now,
		sleep:    sleep,
	}, nil
}

// wait returns when the caller may make its call. It returns the error of the
// context when that ends first; the turn of such a caller is lost, not handed
// on, so the limit is never passed.
func (l *limiter) wait(ctx context.Context) error {
	l.mu.Lock()
	now := l.now()
	if !l.started {
		l.started = true
		l.next = now.Add(l.hold)
	}
	at := l.next
	if at.Before(now) {
		at = now
	}
	l.next = at.Add(l.interval)
	l.mu.Unlock()
	return l.sleep(ctx, at.Sub(now))
}

// sleep waits for d, or until the context ends.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
