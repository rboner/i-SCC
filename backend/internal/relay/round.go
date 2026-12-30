package relay

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// Round is what one round did.
type Round struct {
	// Taken is how many rows the round read, Published how many of them the
	// broker confirmed and has a queue for. Those are marked.
	Taken, Published int
	// More says that the round took a whole batch. The next round goes on
	// behind these rows. Without it the relay has been through the outbox,
	// and the next round starts at the oldest row again.
	More bool
}

type letter struct {
	ID         int64
	Exchange   string
	RoutingKey string
	Payload    []byte
	DeliverAt  *time.Time
}

// Once publishes the next rows that are not published yet, at most one batch,
// and marks the ones the broker took. A row that another relay holds at this
// moment is passed over.
//
// A row stays unmarked when the broker refuses the message (a full queue),
// when its confirmation does not come in time, and when the message comes
// back because no queue is bound for it. Only the last is an error,
// ErrUnroutable, and it is returned after the other rows of the round were
// marked. A row that stays is not taken again before the relay has been
// through the rest of the outbox: a queue that is full must not hold up the
// messages for the other queues.
func (r *Relay) Once(caller context.Context, db DB) (Round, error) {
	// A round has three times the wait for its confirmations in all: a
	// database that keeps its connection and stops answering would hold the
	// round, and with it the relay, for as long as that lasts.
	ctx, done := context.WithTimeout(caller, 3*r.wait)
	defer done()
	if r.stale {
		if err := r.renew(); err != nil {
			return Round{}, err
		}
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return Round{}, fmt.Errorf("begin a round of the relay: %w", err)
	}
	defer rollback(ctx, tx)
	letters, err := r.nextBatch(ctx, tx)
	if err != nil {
		return Round{}, fmt.Errorf("read the outbox: %w", err)
	}
	round := Round{Taken: len(letters), More: len(letters) == r.batch}
	if len(letters) == 0 {
		r.after = 0
		return round, nil
	}

	confirmations, err := r.publish(ctx, letters)
	if err != nil {
		return round, err
	}
	acked, late := r.confirmed(ctx, confirmations)
	// Before anything below can fail: whatever comes of this round, the next
	// one does not publish on a channel that still owes something.
	r.stale = r.stale || late
	if late && caller.Err() != nil {
		return round, fmt.Errorf("wait for the broker to confirm %d outbox rows: %w", len(letters), caller.Err())
	}
	returned := r.returned()

	took := taken(letters, acked, returned)
	if err := mark(ctx, tx, took); err != nil {
		return round, fmt.Errorf("mark %d outbox rows as published: %w", len(took), err)
	}
	round.Published = len(took)
	r.after = 0
	if round.More {
		r.after = letters[len(letters)-1].ID
	}
	if len(returned) > 0 {
		return round, unroutable(returned)
	}
	return round, nil
}

func (r *Relay) nextBatch(ctx context.Context, tx pgx.Tx) ([]letter, error) {
	rows, err := tx.Query(ctx,
		`select id, exchange, routing_key, payload, deliver_at from outbox
		 where published_at is null and id > $1 order by id limit $2 for update skip locked`, r.after, r.batch)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[letter])
}

// messageID is how a message that comes back is recognised.
func (l letter) messageID() string { return strconv.FormatInt(l.ID, 10) }

func (l letter) message() amqp.Publishing {
	message := amqp.Publishing{
		// The broker writes the message to disk before it confirms.
		DeliveryMode: amqp.Persistent,
		ContentType:  "application/json",
		MessageId:    l.messageID(),
		Body:         l.Payload,
	}
	if l.DeliverAt != nil {
		// A repeat: the queue holds the message until then.
		message.Headers = broker.DeliverAt(*l.DeliverAt)
	}
	return message
}

func (r *Relay) publish(ctx context.Context, letters []letter) ([]*amqp.DeferredConfirmation, error) {
	confirmations := make([]*amqp.DeferredConfirmation, len(letters))
	for i, l := range letters {
		// mandatory: a message that no queue takes comes back, and is not
		// dropped without a word.
		const mandatory, immediate = true, false
		var err error
		confirmations[i], err = r.ch.PublishWithDeferredConfirmWithContext(ctx, l.Exchange, l.RoutingKey, mandatory, immediate, l.message())
		if err != nil {
			return nil, fmt.Errorf("publish outbox row %d: %w", l.ID, err)
		}
	}
	return confirmations, nil
}

// confirmed waits for the confirmations of a round and says which messages the
// broker took, and whether some confirmations came too late. When the time is
// over, the ones behind are still looked at, without waiting: one queue that
// is slow must not undo what the others confirmed.
//
// It comes before the look at what was returned. The broker also confirms a
// message it could not route, and sends that message back before it confirms
// it: once a confirmation is here, the return of the same message is here too,
// if there is one.
func (r *Relay) confirmed(ctx context.Context, confirmations []*amqp.DeferredConfirmation) (acked []bool, late bool) {
	limit, cancel := context.WithTimeout(ctx, r.wait)
	defer cancel()
	acked = make([]bool, len(confirmations))
	for i, confirmation := range confirmations {
		if !arrives(confirmation, limit.Done()) {
			late = true
			continue
		}
		acked[i] = confirmation.Acked()
	}
	return acked, late
}

// arrives waits for a confirmation until the time is over. One that is here
// already counts after that as well.
func arrives(confirmation *amqp.DeferredConfirmation, over <-chan struct{}) bool {
	select {
	case <-confirmation.Done():
		return true
	default:
	}
	select {
	case <-confirmation.Done():
		return true
	case <-over:
		return false
	}
}

// taken returns the rows that the broker confirmed and has a queue for.
func taken(letters []letter, acked []bool, returned map[string]amqp.Return) []int64 {
	var took []int64
	for i, l := range letters {
		if _, back := returned[l.messageID()]; acked[i] && !back {
			took = append(took, l.ID)
		}
	}
	return took
}

// mark ends the transaction of a round.
func mark(ctx context.Context, tx pgx.Tx, took []int64) error {
	if len(took) > 0 {
		if _, err := tx.Exec(ctx, "update outbox set published_at = now() where id = any($1)", took); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func unroutable(returned map[string]amqp.Return) error {
	var what []string
	for id, back := range returned {
		what = append(what, fmt.Sprintf("row %s to %s with the key %s (%d %s)", id, back.Exchange, back.RoutingKey, back.ReplyCode, back.ReplyText))
	}
	return fmt.Errorf("%w: %s", ErrUnroutable, strings.Join(what, "; "))
}
