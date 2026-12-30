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
	// Idle is how long the relay waits when it has been through the outbox.
	Idle = 200 * time.Millisecond
)

// ErrUnroutable says that the broker has no queue for a message. The row is
// not marked. This is not a fault of the message: a queue or a binding is
// missing, and the process that finds it should stop.
var ErrUnroutable = errors.New("the broker has no queue for a message of the outbox")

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

	// The channel of the moment and what it reports. They are replaced after
	// a round that did not get all its confirmations.
	ch      *amqp.Channel
	returns chan amqp.Return
	closed  chan *amqp.Error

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
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Relay) open() error {
	ch, err := r.conn.Channel()
	if err != nil {
		return fmt.Errorf("open an AMQP channel for the relay: %w", err)
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		return fmt.Errorf("switch on publisher confirms: %w", err)
	}
	r.ch = ch
	// The client hands over a returned message while it reads from the
	// connection. With no room it waits five seconds and then drops the
	// return, and the confirmation behind it would mark a row that no queue
	// took. So there is room for every message of a round, and no return of
	// an earlier round is ever left in here: see the end of Once.
	r.returns = ch.NotifyReturn(make(chan amqp.Return, r.batch))
	r.closed = ch.NotifyClose(make(chan *amqp.Error, 1))
	return nil
}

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
func (r *Relay) Once(ctx context.Context, db DB) (Round, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return Round{}, fmt.Errorf("begin a round of the relay: %w", err)
	}
	defer rollback(ctx, tx)

	rows, err := tx.Query(ctx,
		`select id, exchange, routing_key, payload, deliver_at from outbox
		 where published_at is null and id > $1 order by id limit $2 for update skip locked`, r.after, r.batch)
	if err != nil {
		return Round{}, fmt.Errorf("read the outbox: %w", err)
	}
	letters, err := pgx.CollectRows(rows, pgx.RowToStructByPos[letter])
	if err != nil {
		return Round{}, fmt.Errorf("read the outbox: %w", err)
	}
	round := Round{Taken: len(letters), More: len(letters) == r.batch}
	if len(letters) == 0 {
		r.after = 0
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
	late := false
	for i, confirmation := range confirmations {
		select {
		case <-confirmation.Done():
		default:
			select {
			case <-confirmation.Done():
			case <-limit.Done():
				if ctx.Err() != nil {
					return round, fmt.Errorf("wait for the broker to confirm outbox row %d: %w", letters[i].ID, ctx.Err())
				}
				// The time of this round is over, and this row stays. The
				// rows behind it are still looked at, without waiting: one
				// queue that is slow must not undo what the others confirmed.
				late = true
				continue
			}
		}
		confirmed[i] = confirmation.Acked()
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
	r.after = 0
	if round.More {
		r.after = letters[len(letters)-1].ID
	}

	if late {
		// What this channel still owes, a confirmation or a return, must not
		// turn up in a later round. A new channel owes nothing.
		_ = r.ch.Close()
		if err := r.open(); err != nil {
			return round, err
		}
	}
	if len(returned) > 0 {
		var what []string
		for id, back := range returned {
			what = append(what, fmt.Sprintf("row %s to %s with the key %s (%d %s)", id, back.Exchange, back.RoutingKey, back.ReplyCode, back.ReplyText))
		}
		return round, fmt.Errorf("%w: %s", ErrUnroutable, strings.Join(what, "; "))
	}
	return round, nil
}

// returned reads the messages that came back in this round, by the id of
// their row. It does not wait.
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
// For that the database has to be a pool.
//
// idle is how long it waits after it has been through the outbox. When the
// broker did not take every row on the way, it says so and waits a second.
func (r *Relay) Run(ctx context.Context, db DB, idle time.Duration, log *slog.Logger) error {
	left := 0 // rows the broker did not take since the relay last started at the oldest
	for {
		round, err := r.Once(ctx, db)
		left += round.Taken - round.Published
		pause := idle
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, ErrUnroutable):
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
		if !round.More {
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
