package worker

import (
	"context"
	"time"

	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/sender"
)

// call makes the call for a row this worker has claimed and writes what came
// of it. A stop of the worker does not end it: the call is on its way, and
// its result belongs into the row.
func (c *consumer) call(ctx context.Context, m delivery.Message, claim delivery.Claim) {
	w := c.w
	ctx = context.WithoutCancel(ctx)
	// When all the handlers stand here at once, the last one waits for one
	// interval for each before it: a third of a second for first attempts, half
	// a second for repeats. A 429 that comes in that time does not stop them.
	_ = c.gate.wait(ctx)
	if left := claim.LeaseUntil.Sub(w.now()); left < w.cfg.MinLease {
		// Too little of the lease for a call and its result: another worker
		// could be given the row while this one still waits for the answer.
		// No call is made. The row stays claimed, and the sweeper ends the
		// attempt when the lease is over.
		w.log.Warn("too little of the lease is left for a call", "delivery", m.DeliveryID, "attempt", m.AttemptNo, "left", left)
		return
	}
	result := w.send.Send(ctx, m.DeliveryID, sender.Message{
		Channel: claim.Channel,
		Address: claim.Address,
		Subject: claim.Subject,
		Text:    claim.Body,
	})
	answered := w.now()
	w.mu.Lock()
	w.answers[Answer{claim.Channel, result.Kind}]++
	w.mu.Unlock()
	if result.Kind == delivery.RateLimited {
		c.pauseChannel(ctx, m, claim.Channel, answered.Add(result.RetryAfter))
	}
	c.writeResult(ctx, m, claim, result)
}

// pauseChannel is for a 429, which is about the channel and not about this
// message: the channel is paused for as long as the provider asked. That is
// written apart from the result, and also when the lease is lost by now, or a
// 429 that comes late would lose the pause. It is tried for as long as the
// pause would last.
func (c *consumer) pauseChannel(ctx context.Context, m delivery.Message, channel string, until time.Time) {
	c.persist(ctx, until, "pause the channel", m, func(ctx context.Context) error {
		return delivery.PauseChannel(ctx, c.w.db, channel, until)
	})
}

// writeResult is the holder's to do while the lease lasts. After that the
// sweeper owns the row.
func (c *consumer) writeResult(ctx context.Context, m delivery.Message, claim delivery.Claim, result delivery.Result) {
	w := c.w
	tries := 0
	c.persist(ctx, claim.LeaseUntil, "write the result", m, func(ctx context.Context) error {
		tries++
		written, err := delivery.Finish(ctx, w.db, m.DeliveryID, claim.Token, result, w.now(), w.cfg.Backoff)
		switch {
		case err != nil || written:
		case tries == 1:
			w.log.Warn("the lease was lost before the result was written", "delivery", m.DeliveryID, "attempt", m.AttemptNo, "result", result.Kind)
		default:
			// An earlier try failed, and this one finds the row no longer
			// claimed. Either that try did write and only its answer was
			// lost, or the lease ran out in between: the row says which.
			w.log.Warn("the row is no longer claimed: an earlier try has written the result, or the lease was lost", "delivery", m.DeliveryID, "attempt", m.AttemptNo, "result", result.Kind)
		}
		return err
	})
}

// persist repeats a write until it succeeds, and gives up at the moment
// after which the write has no use. Each try has a time limit of its own:
// a write that waits for a database that does not answer, or for a row that
// somebody else holds, would otherwise keep its connection for ever.
func (c *consumer) persist(ctx context.Context, until time.Time, what string, m delivery.Message, write func(context.Context) error) {
	w := c.w
	for {
		try, done := context.WithTimeout(ctx, w.cfg.Write)
		err := write(try)
		done()
		if err == nil {
			return
		}
		w.log.Error("the database failed; "+what+" will be tried again", "delivery", m.DeliveryID, "attempt", m.AttemptNo, "error", err)
		if !w.now().Before(until) {
			w.log.Error("gave up: it is too late to "+what, "delivery", m.DeliveryID, "attempt", m.AttemptNo)
			return
		}
		_ = sleep(ctx, w.cfg.Pause)
	}
}
