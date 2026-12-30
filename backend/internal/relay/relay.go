// Package relay moves the messages of the outbox into the broker.
//
// PostgreSQL and RabbitMQ cannot commit together. A change of state therefore
// writes its message into the table outbox, in its own transaction, and the
// relay publishes the row afterwards and marks it. Between the two the relay
// can stop, and then the message is published a second time. That is
// harmless: a message only asks for an attempt, and one claim of it wins.
package relay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

const (
	// Batch is how many rows one round takes.
	Batch = 100
	// ConfirmWait is how long a round waits for the broker to confirm what
	// it published.
	ConfirmWait = 5 * time.Second
	// Idle is how long the relay waits when the outbox is empty, or when
	// the broker did not take everything.
	Idle = 200 * time.Millisecond
)

// ErrUnroutable says that the broker has no queue for a message. The row is
// not marked. This is not a fault of the message: an exchange, a queue or a
// binding is missing, and the process that finds it should stop.
var ErrUnroutable = errors.New("the broker has no queue for a message of the outbox")

// DB is a pool or a connection.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Relay publishes on an AMQP channel of its own.
type Relay struct {
	ch      *amqp.Channel
	returns chan amqp.Return
	batch   int
	wait    time.Duration
}

// New switches the channel to publisher confirms and listens for messages
// that come back. The channel must be used for nothing else.
func New(ch *amqp.Channel, batch int, wait time.Duration) (*Relay, error) {
	if batch < 1 || wait <= 0 {
		return nil, fmt.Errorf("a relay with a batch of %d and a wait of %v", batch, wait)
	}
	if err := ch.Confirm(false); err != nil {
		return nil, fmt.Errorf("switch on publisher confirms: %w", err)
	}
	// The client hands a returned message over while it reads from the
	// connection, and waits when nobody takes it. Room for one whole round
	// keeps it from waiting: a round reads the returns only at its end.
	returns := ch.NotifyReturn(make(chan amqp.Return, batch))
	return &Relay{ch: ch, returns: returns, batch: batch, wait: wait}, nil
}

// Round is what one round did.
type Round struct {
	// Taken is how many rows the round read, Published how many of them the
	// broker confirmed and has a queue for. Those are marked.
	Taken, Published int
}

type letter struct {
	ID         int64
	Exchange   string
	RoutingKey string
	Payload    []byte
	DeliverAt  *time.Time
}

// Once publishes the oldest rows that are not published yet, at most one
// batch, and marks the ones the broker took. A row that another relay holds
// at this moment is passed over.
//
// A row stays unmarked, for a later round, when the broker refuses the
// message (a full queue), when its confirmation does not come in time, and
// when the message comes back because no queue is bound for it. Only the last
// is an error, ErrUnroutable, and it is returned after the other rows of the
// round were marked.
func (r *Relay) Once(ctx context.Context, db DB) (Round, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return Round{}, fmt.Errorf("begin a round of the relay: %w", err)
	}
	defer rollback(ctx, tx)

	rows, err := tx.Query(ctx,
		`select id, exchange, routing_key, payload, deliver_at from outbox
		 where published_at is null order by id limit $1 for update skip locked`, r.batch)
	if err != nil {
		return Round{}, fmt.Errorf("read the outbox: %w", err)
	}
	letters, err := pgx.CollectRows(rows, pgx.RowToStructByPos[letter])
	if err != nil {
		return Round{}, fmt.Errorf("read the outbox: %w", err)
	}
	round := Round{Taken: len(letters)}
	if len(letters) == 0 {
		return round, nil
	}

	confirmations := make([]*amqp.DeferredConfirmation, len(letters))
	for i, l := range letters {
		message := amqp.Publishing{
			// The broker writes the message to disk before it confirms.
			DeliveryMode: amqp.Persistent,
			ContentType:  "application/json",
			// A message that comes back is recognised by this.
			MessageId: strconv.FormatInt(l.ID, 10),
			Body:      l.Payload,
		}
		if l.DeliverAt != nil {
			// A repeat: the queue holds the message until then.
			message.Headers = broker.DeliverAt(*l.DeliverAt)
		}
		// mandatory: a message that no queue takes comes back, and is not
		// dropped without a word.
		confirmations[i], err = r.ch.PublishWithDeferredConfirmWithContext(ctx, l.Exchange, l.RoutingKey, true, false, message)
		if err != nil {
			return round, fmt.Errorf("publish outbox row %d: %w", l.ID, err)
		}
	}

	// All confirmations first, and the returns after them. The broker also
	// confirms a message it could not route, and sends that message back
	// before it confirms it: once a confirmation is here, the return of the
	// same message is here too, if there is one.
	limit, cancel := context.WithTimeout(ctx, r.wait)
	defer cancel()
	confirmed := make([]bool, len(letters))
	for i, confirmation := range confirmations {
		acked, err := confirmation.WaitContext(limit)
		if err != nil {
			if ctx.Err() != nil {
				return round, fmt.Errorf("wait for the broker to confirm outbox row %d: %w", letters[i].ID, ctx.Err())
			}
			// The time of this round ran out. What is not confirmed stays.
			break
		}
		confirmed[i] = acked
	}
	returned := r.returned()

	var took []int64
	for i, l := range letters {
		if _, back := returned[strconv.FormatInt(l.ID, 10)]; confirmed[i] && !back {
			took = append(took, l.ID)
		}
	}
	if len(took) > 0 {
		if _, err := tx.Exec(ctx, "update outbox set published_at = now() where id = any($1)", took); err != nil {
			return round, fmt.Errorf("mark %d outbox rows as published: %w", len(took), err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return round, fmt.Errorf("mark %d outbox rows as published: %w", len(took), err)
	}
	round.Published = len(took)

	if len(returned) > 0 {
		var what []string
		for id, back := range returned {
			what = append(what, fmt.Sprintf("row %s to %s with the key %s (%d %s)", id, back.Exchange, back.RoutingKey, back.ReplyCode, back.ReplyText))
		}
		return round, fmt.Errorf("%w: %s", ErrUnroutable, strings.Join(what, "; "))
	}
	return round, nil
}

// returned reads the messages that came back since the last round, by the id
// of their row. It does not wait.
func (r *Relay) returned() map[string]amqp.Return {
	back := map[string]amqp.Return{}
	for {
		select {
		case message, open := <-r.returns:
			if !open {
				return back
			}
			back[message.MessageId] = message
		default:
			return back
		}
	}
}

// Run publishes round after round until the context ends, and then returns
// nil. It returns an error when a message has no queue, and when its AMQP
// channel is closed: in both cases the process should stop and start again.
// Any other error, such as a database that does not answer, is logged, and
// the relay tries again after a second, because the rows wait where they are.
func (r *Relay) Run(ctx context.Context, db DB, idle time.Duration, log *slog.Logger) error {
	for {
		round, err := r.Once(ctx, db)
		pause := idle
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, ErrUnroutable):
			return err
		case r.ch.IsClosed():
			// Also without a row to publish: a relay that waits on a closed
			// channel would look alive and publish nothing.
			return errors.Join(errors.New("the AMQP channel of the relay is closed"), err)
		case err != nil:
			log.Error("the relay will try again", "error", err)
			pause = time.Second
		case round.Taken == r.batch && round.Published == round.Taken:
			// A full round that the broker took: more rows may wait.
			pause = 0
		case round.Published < round.Taken:
			log.Warn("the broker did not take every message; they stay in the outbox", "taken", round.Taken, "published", round.Published)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
}

// rollback undoes a round that was not committed. After a commit it does
// nothing. It does not end with the caller's context, which may be over by
// now, and it has a time limit of its own.
func rollback(ctx context.Context, tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}
