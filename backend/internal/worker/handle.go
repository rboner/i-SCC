package worker

import (
	"context"
	"encoding/json"
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/delivery"
)

// handle takes one message through the six steps, and through them again when
// it had to wait or the database failed.
func (c *consumer) handle(ctx context.Context, d amqp.Delivery) {
	var m delivery.Message
	if err := json.Unmarshal(d.Body, &m); err != nil {
		c.reject(d, err)
		return
	}
	for ctx.Err() == nil {
		if c.takeSteps(ctx, d, m) {
			return
		}
	}
	// The worker stops, and this message was not claimed: it is not
	// acknowledged, and goes back to its queue.
}

// takeSteps goes through the steps once and says whether the message is done
// with. When it is not, they start again at the first.
func (c *consumer) takeSteps(ctx context.Context, d amqp.Delivery, m delivery.Message) (done bool) {
	// 1. Look, without a lock. A stale message is dropped here and takes no
	// turn at the rate limit.
	stale, missing, err := c.look(ctx, m)
	if err != nil {
		c.failed(ctx, "look at the row", m, err)
		return false
	}
	if stale {
		c.drop(d, m, missing)
		return true
	}
	// 2. A turn at the rate limit, before the claim: a worker that dies while
	// it waits here has claimed nothing, so nobody has to wonder whether it
	// called.
	if err := c.limit.wait(ctx); err != nil {
		return false
	}
	// 3. Claim: one short transaction that reads the row again, locked, and
	// with it consent, the pause of the channel and the time the row is due.
	claim, err := c.claim(ctx, m)
	if err != nil {
		// Also when the claim was written and only its answer was lost: the
		// next look finds the row taken, and the sweeper ends an attempt that
		// made no call.
		c.failed(ctx, "claim the row", m, err)
		return false
	}
	switch claim.Outcome {
	case delivery.Claimed:
		// 4 and 5. The call and its result.
		c.call(ctx, m, claim)
		// 6. Acknowledge, after the result is committed.
		c.ack(d, m)
		return true
	case delivery.Stale:
		c.drop(d, m, claim.Missing)
		return true
	case delivery.Closed:
		// The row was skipped: the address can no longer be used.
		c.ack(d, m)
		return true
	case delivery.Wait:
		c.waitUntilDue(ctx, m, claim)
		return false
	}
	c.failed(ctx, "claim the row", m, fmt.Errorf("a claim that ended as %q", claim.Outcome))
	return false
}

// look has a time limit, like every other question to the database: a look
// that gets no answer would keep its handler and its connection.
func (c *consumer) look(ctx context.Context, m delivery.Message) (stale, missing bool, err error) {
	ctx, done := context.WithTimeout(ctx, c.w.cfg.Write)
	defer done()
	return delivery.Look(ctx, c.w.db, m)
}

// claim is not ended by a stop of the worker once it has begun. A claim that
// PostgreSQL commits while the worker gives up on it would leave a row that is
// claimed and never called.
func (c *consumer) claim(ctx context.Context, m delivery.Message) (delivery.Claim, error) {
	ctx, done := context.WithTimeout(context.WithoutCancel(ctx), c.w.cfg.Write)
	defer done()
	return delivery.ClaimDelivery(ctx, c.w.db, m, c.w.now())
}

// waitUntilDue waits for a row that cannot be claimed yet. The message stays
// unacknowledged meanwhile. The clock can be set back during the wait, so it is
// over when the clock says so.
func (c *consumer) waitUntilDue(ctx context.Context, m delivery.Message, claim delivery.Claim) {
	w := c.w
	if claim.Early {
		w.early.Add(1)
		w.log.Warn("a message arrived before its row was due", "delivery", m.DeliveryID, "attempt", m.AttemptNo, "early", claim.Until.Sub(w.now()))
	}
	for left := claim.Until.Sub(w.now()); left > 0 && ctx.Err() == nil; left = claim.Until.Sub(w.now()) {
		_ = sleep(ctx, left)
	}
}

// failed is for a failure of the database before the claim. The message is
// kept, unacknowledged, and after a pause the steps start again at the
// first. It is never acknowledged, rejected or put back for this.
func (c *consumer) failed(ctx context.Context, what string, m delivery.Message, err error) {
	if ctx.Err() != nil {
		return
	}
	c.w.log.Error("the database failed; "+what+" will be tried again", "delivery", m.DeliveryID, "attempt", m.AttemptNo, "error", err)
	_ = sleep(ctx, c.w.cfg.Pause)
}

// reject is for a message that a worker cannot read. It will not become one it
// can, and the broker puts a rejected message into the dead letter queue.
func (c *consumer) reject(d amqp.Delivery, cause error) {
	c.w.log.Error("a message that cannot be read goes to the dead letter queue", "queue", c.queue, "error", cause)
	if err := d.Reject(false); err != nil {
		c.w.log.Warn("a message could not be rejected", "queue", c.queue, "error", err)
	}
}

// drop acknowledges a stale message: its attempt was made, or belongs to
// another message. A message whose row does not exist is stale too, and that
// one is worth an error in the log.
func (c *consumer) drop(d amqp.Delivery, m delivery.Message, missing bool) {
	if missing {
		c.w.log.Error("a message for a delivery that does not exist is dropped", "queue", c.queue, "delivery", m.DeliveryID, "attempt", m.AttemptNo)
	}
	c.ack(d, m)
}

func (c *consumer) ack(d amqp.Delivery, m delivery.Message) {
	if err := d.Ack(false); err != nil {
		// The message comes again, and is stale then.
		c.w.log.Warn("a message could not be acknowledged", "queue", c.queue, "delivery", m.DeliveryID, "attempt", m.AttemptNo, "error", err)
	}
}
