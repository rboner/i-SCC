// Package deadletter clears the dead letter queues of messages that say
// nothing any more.
//
// What is dead is a row in PostgreSQL, and a redrive decides there. AMQP
// cannot list a queue without taking its messages, so clearing one means to
// take them all, drop the stale ones and give the others back.
package deadletter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
)

// Cleared is what Clear did with the messages of one queue.
type Cleared struct {
	// Dropped messages belong to no dead row: the row was put back, or is
	// open because the broker gave the message up by itself, or is gone, or
	// the message cannot be read.
	Dropped int
	// Kept messages belong to rows that are dead, of other campaigns.
	Kept int
}

// Clear takes every message out of the dead letter queue of a channel, drops
// the stale ones one by one, and gives the others back together at the end.
// Until then they stay unacknowledged, so that the queue empties and none is
// seen twice. It uses an AMQP channel of its own and closes it: whatever goes
// wrong on the way, the broker then has every message that was not dropped.
//
// A run that ends early leaves stale messages behind, and the next one
// finds them. So does a run next to another one: it does not see what the other
// one holds, and that one may have looked at a row before it was put back.
func Clear(ctx context.Context, conn *amqp.Connection, db delivery.Reader, channel string, log *slog.Logger) (done Cleared, err error) {
	queue := broker.DeadLetterQueue(channel)
	ch, err := conn.Channel()
	if err != nil {
		return done, fmt.Errorf("open an AMQP channel for %s: %w", queue, err)
	}
	defer func() {
		if closing := ch.Close(); closing != nil && !errors.Is(closing, amqp.ErrClosed) {
			err = errors.Join(err, fmt.Errorf("close the AMQP channel for %s: %w", queue, closing))
		}
	}()
	// Until the queue is empty, and not until a number that it had at the
	// start: messages arrive meanwhile.
	for {
		// The question to the database would see it too, but a letter that
		// cannot be read asks none.
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		d, found, err := ch.Get(queue, false)
		if err != nil {
			return done, fmt.Errorf("take a message of %s: %w", queue, err)
		}
		if !found {
			break
		}
		// Only the row and the number of the attempt are read. Everything
		// else about a dead letter is in the row.
		var m delivery.Message
		dead := false
		if err := json.Unmarshal(d.Body, &m); err != nil {
			log.Warn("a dead letter that cannot be read is dropped", "queue", queue, "bytes", len(d.Body))
		} else if dead, err = delivery.StillDead(ctx, db, m); err != nil {
			return done, err
		}
		if dead {
			done.Kept++
			continue
		}
		if err := d.Ack(false); err != nil {
			return done, fmt.Errorf("drop a message of %s: %w", queue, err)
		}
		done.Dropped++
	}
	if done.Kept > 0 {
		// Tag 0 and multiple: every message that is not acknowledged.
		if err := ch.Nack(0, true, true); err != nil {
			return done, fmt.Errorf("give %d messages back to %s: %w", done.Kept, queue, err)
		}
	}
	return done, nil
}
