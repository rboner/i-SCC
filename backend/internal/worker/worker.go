// Package worker reads the queues and makes the calls to the provider.
//
// A message only asks: "make attempt N of this row". What happens is decided
// by the row in PostgreSQL. For every message the worker goes through six
// steps: it looks at the row, takes its turn at the rate limit, claims the
// row, calls the provider, writes the result, and acknowledges the message.
//
// consumer.go reads a queue, handle.go has the six steps of a message, call.go
// the call and its result, and limiter.go the rate limit.
package worker

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/sender"
)

// Sender makes the call to the provider. internal/sender has the real one.
type Sender interface {
	Send(ctx context.Context, deliveryID string, m sender.Message) delivery.Result
}

// DB is a pool.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Worker consumes the send and the retry queue of both channels.
type Worker struct {
	conn *amqp.Connection
	db   DB
	send Sender
	cfg  Config
	log  *slog.Logger
	now  func() time.Time

	early atomic.Int64

	mu      sync.Mutex
	answers map[Answer]int64
}

// New returns a worker on a connection of broker.Dial.
func New(conn *amqp.Connection, db DB, send Sender, cfg Config, log *slog.Logger) (*Worker, error) {
	if err := cfg.check(); err != nil {
		return nil, err
	}
	return &Worker{conn: conn, db: db, send: send, cfg: cfg, log: log, now: time.Now, answers: map[Answer]int64{}}, nil
}

// Early returns how often a message arrived before its row was due. The
// broker is meant to hold a repeat until then. Its clock is not exactly the
// worker's, so now and then one comes a few milliseconds early and waits
// here; a number that keeps growing fast means that the broker holds nothing.
func (w *Worker) Early() int64 { return w.early.Load() }

// Run consumes until the context ends, and then returns nil: it takes no new
// message, lets the calls that are on their way write their results, and
// puts back what it had not claimed. It returns an error when a consumer
// cannot go on, because its AMQP channel was closed or the broker cancelled
// it; the other consumers are stopped in the same way first. The process
// should then end and start again.
func (w *Worker) Run(ctx context.Context) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	consumers, err := w.subscribeAll()
	if err != nil {
		stop()
		for _, started := range consumers {
			_ = started.run(ctx)
		}
		return err
	}

	ended := make(chan error, len(consumers))
	for _, c := range consumers {
		go func() { ended <- c.run(ctx) }()
	}
	var first error
	for range consumers {
		if err := <-ended; err != nil && first == nil {
			first = err
		}
		// One consumer that ends, ends them all: the process stops as a whole.
		stop()
	}
	return first
}

// subscribeAll starts a consumer for the send and the retry queue of both
// channels. With an error it returns the ones that had started.
func (w *Worker) subscribeAll() ([]*consumer, error) {
	var consumers []*consumer
	for _, channel := range []string{broker.SMS, broker.Email} {
		sending, err := w.subscribe(broker.SendQueue(channel), w.cfg.SendRate, w.cfg.SendHandlers)
		if err != nil {
			return consumers, err
		}
		consumers = append(consumers, sending)
		repeating, err := w.subscribe(broker.RetryQueue(channel), w.cfg.RetryRate, w.cfg.RetryHandlers)
		if err != nil {
			return consumers, err
		}
		consumers = append(consumers, repeating)
	}
	return consumers, nil
}

// Answer is a channel and what the provider said, as the kind of a result.
type Answer struct{ Channel, Kind string }

// Answers returns how often each answer has come since the worker began.
func (w *Worker) Answers() map[Answer]int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return maps.Clone(w.answers)
}
