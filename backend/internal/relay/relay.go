// Package relay moves the messages of the outbox into the broker.
//
// PostgreSQL and RabbitMQ cannot commit together. A change of state therefore
// writes its message into the table outbox, in its own transaction, and the
// relay publishes the row afterwards and marks it. Between the two the relay
// can stop, and then the message is published a second time. That is
// harmless: a message only asks for an attempt, and one claim of it wins.
//
// round.go has one round through the outbox, and channel.go the AMQP channel
// it publishes on.
package relay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	// Batch is how many rows one round takes.
	Batch = 100
	// ConfirmWait is how long a round waits for the broker to confirm what
	// it published.
	ConfirmWait = 5 * time.Second
	// Idle is how long the relay waits when it has been through the outbox.
	Idle = 200 * time.Millisecond
)

// ErrUnroutable says that the broker has no queue for a message. The row is
// not marked. This is not a fault of the message: a queue or a binding is
// missing, and the process that finds it should stop.
var ErrUnroutable = errors.New("the broker has no queue for a message of the outbox")

// ErrSilent says that the broker did not answer a request of the relay in
// time. The relay cannot go on with a channel it cannot replace, and the
// process that runs it should stop.
var ErrSilent = errors.New("the broker does not answer")

// DB is a pool. A single connection has Begin too, which serves a test, but a
// connection that is lost does not come back, and a pool opens a new one.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Relay publishes on an AMQP channel of its own. It is used by one goroutine.
type Relay struct {
	conn  *amqp.Connection
	batch int
	wait  time.Duration

	// The channel of the moment and what it reports. A round that did not
	// get all its confirmations makes it stale, and the next round replaces
	// it before it publishes.
	channel
	stale bool

	// after is the last row the relay looked at on its way through the
	// outbox, and 0 when the next round starts at the oldest row again.
	after int64
}

// New opens a channel on the connection, with publisher confirms. The
// connection should come from broker.Dial: a publish on any other one can
// wait for ever on a broker that has stopped reading.
func New(conn *amqp.Connection, batch int, wait time.Duration) (*Relay, error) {
	if batch < 1 || wait <= 0 {
		return nil, fmt.Errorf("a relay with a batch of %d and a wait of %v", batch, wait)
	}
	r := &Relay{conn: conn, batch: batch, wait: wait}
	var err error
	if r.channel, err = r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

// Run publishes round after round until the context ends, and then returns
// nil. It returns an error when a message has no queue, and when its AMQP
// channel is closed or the broker no longer answers: in each case the
// process should stop and start again.
// Any other error, such as a database that does not answer, is logged, and
// the relay tries again after a second, because the rows wait where they are.
// For that the database has to be a pool.
//
// idle is how long it waits after it has been through the outbox. When the
// broker did not take every row on the way, it says so and waits a second.
func (r *Relay) Run(ctx context.Context, db DB, idle time.Duration, log *slog.Logger) error {
	left := 0 // rows the broker did not take since the relay last started at the oldest
	for {
		round, err := r.Once(ctx, db)
		if err == nil {
			// Only a round that went through says what the broker took: a
			// round that failed marks nothing, and its rows come again.
			left += round.Taken - round.Published
		}
		pause := idle
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, ErrUnroutable), errors.Is(err, ErrSilent):
			return err
		case r.ch.IsClosed():
			// Also without a row to publish: a relay that waits on a closed
			// channel would look alive and publish nothing.
			return errors.Join(r.gone(), err)
		case err != nil:
			log.Error("the relay will try again", "error", err)
			pause = time.Second
		case round.More:
			// More rows may wait behind these.
			pause = 0
		case left > 0:
			log.Warn("the broker did not take every message; they stay in the outbox", "rows", left)
			pause = time.Second
		}
		if err == nil && !round.More {
			left = 0
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
}

// gone says that the channel is closed, with the reason of the broker when it
// gave one: a row that names an exchange that does not exist, for example,
// is not returned, the broker closes the channel for it.
func (r *Relay) gone() error {
	select {
	case reason := <-r.closed:
		if reason != nil {
			return fmt.Errorf("the AMQP channel of the relay is closed: %w", reason)
		}
	default:
	}
	return errors.New("the AMQP channel of the relay is closed")
}

// rollback undoes a round that was not committed. After a commit it does
// nothing. It does not end with the caller's context, which may be over by
// now, and it has a time limit of its own.
func rollback(ctx context.Context, tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}
