package worker

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
)

// kinds are the two kinds of queue of a channel, each with a way to give it
// a number of its own. The retry queue has its own rate and its own number
// of handlers; a test with one kind only would not notice a retry queue that
// was given the numbers of the send queue.
var kinds = map[string]struct {
	queue string
	// set gives the queue the value and the other kind another one.
	rate     func(c *Config, mine, other float64)
	handlers func(c *Config, mine, other int)
}{
	"first attempts": {
		queue:    broker.SendQueue(broker.SMS),
		rate:     func(c *Config, mine, other float64) { c.SendRate, c.RetryRate = mine, other },
		handlers: func(c *Config, mine, other int) { c.SendHandlers, c.RetryHandlers = mine, other },
	},
	"repeats": {
		queue:    broker.RetryQueue(broker.SMS),
		rate:     func(c *Config, mine, other float64) { c.RetryRate, c.SendRate = mine, other },
		handlers: func(c *Config, mine, other int) { c.RetryHandlers, c.SendHandlers = mine, other },
	},
}

// The worker takes no more messages out of a queue than it has handlers for:
// the rest stays in the broker, where another worker can get it, and where a
// pause does not pile it up in memory.
func TestNoMoreMessagesAreTakenThanAreInWork(t *testing.T) {
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			b := start(t)
			release := make(chan struct{})
			defer close(release)
			b.provider.hold = release
			b.direct(kind.queue, 6)
			cfg := quick()
			kind.handlers(&cfg, 2, 5)
			b.run(cfg, nil)
			eventually(t, 5*time.Second, "two calls are on their way", func() bool { return b.provider.count() == 2 })
			time.Sleep(300 * time.Millisecond) // time for a third, if the worker took one
			if n := b.ready(kind.queue); n != 4 {
				t.Errorf("%d of six messages wait in the queue with two handlers at work, want 4", n)
			}
			if n := b.provider.count(); n != 2 {
				t.Errorf("%d calls are on their way with two handlers", n)
			}
		})
	}
}

// A consumer makes no call in the time after its first message: it may have
// taken the queue over from a worker whose calls are still on their way.
func TestTheFirstCallOfAConsumerIsHeld(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.flush()
	cfg := quick()
	cfg.Hold = 600 * time.Millisecond
	w := b.run(cfg, nil)
	b.until(sms, delivery.Sent)
	if held := b.provider.got(sms)[0].at.Sub(w.started); held < 600*time.Millisecond {
		t.Errorf("the first call came %v after the worker started, with a hold of 600 ms", held)
	}
}

// The calls of one queue keep to its rate, with several handlers at work.
func TestTheCallsOfAQueueKeepToItsRate(t *testing.T) {
	const messages, perSecond = 16, 50
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			b := start(t)
			ids := b.direct(kind.queue, messages)
			cfg := quick()
			kind.rate(&cfg, perSecond, 1000)
			b.run(cfg, nil)
			var at []time.Time
			for _, id := range ids {
				b.until(id, delivery.Sent)
				at = append(at, b.provider.got(id)[0].at)
			}
			first, last := at[0], at[0]
			for _, moment := range at {
				if moment.Before(first) {
					first = moment
				}
				if moment.After(last) {
					last = moment
				}
			}
			// A turn is never early. A call follows its turn after the claim,
			// which takes a few milliseconds, and more on a busy machine. When
			// the first call is the late one, the calls lie closer than their
			// turns. At twice the rate they would take 150 ms, and that still fails.
			shortest := time.Duration(messages-1) * time.Second / perSecond
			if took := last.Sub(first); took < shortest-100*time.Millisecond || took > 5*time.Second {
				t.Errorf("%d calls at %d a second lie %v apart from first to last, want about %v", messages, perSecond, took, shortest)
			}
		})
	}
}

// The database holds up the claims for a moment and then answers them all at
// once. The calls go out one after the other all the same.
func TestCallsDoNotGoTogetherAfterTheDatabaseWaited(t *testing.T) {
	const messages, perSecond = 8, 20
	ctx := context.Background()
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			b := start(t)
			ids := b.direct(kind.queue, messages)
			cfg := quick()
			kind.rate(&cfg, perSecond, 1000)
			kind.handlers(&cfg, messages, 1)
			// A connection for each claim that waits. A pool has as many as the
			// machine has processors, and four at least, if nothing is said.
			many := b.db.Config()
			many.MaxConns = messages + 4
			wide, err := pgxpool.NewWithConfig(ctx, many)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(wide.Close)
			// Reading is allowed, and a claim is not.
			tx, err := b.db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, "lock table deliveries in exclusive mode"); err != nil {
				t.Fatal(err)
			}
			b.run(cfg, wide)
			eventually(t, 5*time.Second, "every claim waits", func() bool {
				var waiting int
				if err := b.db.QueryRow(ctx, "select count(*) from pg_locks where relation = 'deliveries'::regclass and not granted").Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				return waiting == messages
			})
			if n := b.provider.count(); n != 0 {
				t.Fatalf("%d calls before a claim", n)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			var at []time.Time
			for _, id := range ids {
				b.until(id, delivery.Sent)
				at = append(at, b.provider.got(id)[0].at)
			}
			slices.SortFunc(at, time.Time.Compare)
			shortest := time.Duration(messages-1) * time.Second / perSecond
			if took := at[len(at)-1].Sub(at[0]); took < shortest-30*time.Millisecond {
				t.Errorf("%d calls at %d a second came within %v, want about %v", messages, perSecond, took, shortest)
			}
		})
	}
}
