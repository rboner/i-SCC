// Package worker reads the queues and makes the calls to the provider.
//
// A message only asks: "make attempt N of this row". What happens is decided
// by the row in PostgreSQL. For every message the worker goes through six
// steps: it looks at the row, takes its turn at the rate limit, claims the
// row, calls the provider, writes the result, and acknowledges the message.
package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	mathrand "math/rand/v2"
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

// Config is what can be set on a worker.
type Config struct {
	// Calls a second, for the queue of first attempts and for the queue of
	// repeats of one channel. Together they stay under what the provider
	// takes in a second, with room for calls that take longer on their way
	// than those behind them.
	SendRate, RetryRate float64
	// How many messages of one queue are in work at the same time. The
	// broker hands out no more than this before one is acknowledged.
	SendHandlers, RetryHandlers int
	// Hold is how long a consumer makes no call after its first message. It
	// may just have taken the queue over, and calls of the worker before it
	// may still be on their way.
	Hold time.Duration
	// MinLease is how much of a lease has to be left for a call: the time of
	// the longest call and a moment to write its result.
	MinLease time.Duration
	// Grace is how long the calls that are on their way get to write their
	// results when the worker stops.
	Grace time.Duration
	// Pause is the wait after a failure of the database.
	Pause time.Duration
	// Write is how long one try to write to the database may take, the claim
	// and the result of a call. A database that does not answer, or a row
	// that somebody else holds, must not keep a handler for ever.
	Write time.Duration
	// Backoff is the wait before a repeat.
	Backoff delivery.Backoff
}

// DefaultConfig has the numbers of the plan: 65 and 20 calls a second for a
// provider that takes 100, twenty and ten messages in work, and repeats after
// 2, 4, 8, 16 and 32 seconds, half of each wait random.
func DefaultConfig() Config {
	return Config{
		SendRate:      65,
		RetryRate:     20,
		SendHandlers:  20,
		RetryHandlers: 10,
		Hold:          time.Second,
		MinLease:      sender.Timeout + time.Second,
		Grace:         6 * time.Second,
		Pause:         time.Second,
		Write:         5 * time.Second,
		Backoff:       delivery.Backoff{Unit: time.Second, Random: mathrand.Float64},
	}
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

// Answer is a channel and what the provider said, as the kind of a result.
type Answer struct{ Channel, Kind string }

// Answers returns how often each answer has come since the worker began.
func (w *Worker) Answers() map[Answer]int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return maps.Clone(w.answers)
}

// New returns a worker on a connection of broker.Dial.
func New(conn *amqp.Connection, db DB, send Sender, cfg Config, log *slog.Logger) (*Worker, error) {
	switch {
	case !(cfg.SendRate > 0) || !(cfg.RetryRate > 0):
		return nil, fmt.Errorf("a worker with %v and %v calls a second", cfg.SendRate, cfg.RetryRate)
	case cfg.SendHandlers < 1 || cfg.RetryHandlers < 1:
		return nil, fmt.Errorf("a worker with %d and %d messages in work", cfg.SendHandlers, cfg.RetryHandlers)
	case cfg.Hold < 0 || cfg.MinLease < 0 || cfg.Grace < 0 || cfg.Pause <= 0 || cfg.Write <= 0:
		return nil, fmt.Errorf("a worker with a hold of %v, a least lease of %v, a grace of %v, a pause of %v and %v for a write", cfg.Hold, cfg.MinLease, cfg.Grace, cfg.Pause, cfg.Write)
	case cfg.Backoff.Unit <= 0 || cfg.Backoff.Random == nil:
		return nil, errors.New("a worker without a wait before a repeat")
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

	var consumers []*consumer
	for _, channel := range []string{broker.SMS, broker.Email} {
		for _, q := range []struct {
			queue    string
			rate     float64
			handlers int
		}{
			{broker.SendQueue(channel), w.cfg.SendRate, w.cfg.SendHandlers},
			{broker.RetryQueue(channel), w.cfg.RetryRate, w.cfg.RetryHandlers},
		} {
			c, err := w.subscribe(q.queue, q.rate, q.handlers)
			if err != nil {
				stop()
				for _, started := range consumers {
					_ = started.run(ctx)
				}
				return err
			}
			consumers = append(consumers, c)
		}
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

// consumer reads one queue, on an AMQP channel of its own.
type consumer struct {
	w        *Worker
	queue    string
	handlers int
	// limit gives the turns to claim, and gate lets one call after the other
	// out. Two are needed: claims that the database holds up for a moment are
	// all answered together, and without the gate their calls would be too.
	limit, gate *limiter

	ch         *amqp.Channel
	tag        string
	deliveries <-chan amqp.Delivery
	closed     chan *amqp.Error
	cancelled  chan string
}

func (w *Worker) subscribe(queue string, rate float64, handlers int) (*consumer, error) {
	limit, err := newLimiter(rate, w.cfg.Hold)
	if err != nil {
		return nil, err
	}
	gate, err := newLimiter(rate, 0) // the turns have been held already
	if err != nil {
		return nil, err
	}
	ch, err := w.conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("open an AMQP channel for %s: %w", queue, err)
	}
	// One unacknowledged message for each handler: the broker sends the next
	// one when a handler has acknowledged its last.
	if err := ch.Qos(handlers, 0, false); err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("set how many messages of %s are in work: %w", queue, err)
	}
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("make a name for the consumer of %s: %w", queue, err)
	}
	c := &consumer{w: w, queue: queue, handlers: handlers, limit: limit, gate: gate, ch: ch, tag: queue + "." + hex.EncodeToString(random)}
	c.closed = ch.NotifyClose(make(chan *amqp.Error, 1))
	c.cancelled = ch.NotifyCancel(make(chan string, 1))
	// Acknowledged by hand, after the result is written.
	c.deliveries, err = ch.Consume(queue, c.tag, false, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("consume from %s: %w", queue, err)
	}
	return c, nil
}

// run handles messages until the context ends or the consumer cannot go on,
// and then stops in order.
func (c *consumer) run(ctx context.Context) error {
	// work is over when the worker is told to stop, and when this consumer
	// cannot go on. It ends what is not claimed yet, and never a call that
	// is on its way.
	work, stop := context.WithCancel(ctx)
	defer stop()
	var handlers sync.WaitGroup
	for range c.handlers {
		handlers.Add(1)
		go func() {
			defer handlers.Done()
			for d := range c.deliveries {
				c.handle(work, d)
			}
		}()
	}
	idle := make(chan struct{})
	go func() {
		handlers.Wait()
		close(idle)
	}()

	// Not when the handlers have nothing to do: a handler can wait for a
	// paused channel for a long time, and the consumer has to notice at once
	// that it cannot go on.
	var cause error
	select {
	case <-ctx.Done():
	case _, cancelled := <-c.cancelled:
		// The broker cancels a consumer when its queue is deleted, for
		// example. And when the AMQP channel is closed, the client ends this
		// stream without a value; the reason, if there is one, has then been
		// put into the other stream.
		cause = fmt.Errorf("the broker cancelled the consumer of %s", c.queue)
		if !cancelled {
			cause = c.channelClosed()
		}
	}
	stop()

	// No new message: the broker stops sending, and the client then ends the
	// stream of messages, which lets the handlers that are free go home.
	if !c.ch.IsClosed() {
		if err := c.ch.Cancel(c.tag, false); err != nil {
			c.w.log.Warn("the consumer could not be cancelled", "queue", c.queue, "error", err)
		}
	}
	select {
	case <-idle:
	case <-time.After(c.w.cfg.Grace):
		c.w.log.Warn("calls are still on their way after the time they were given; their messages come back", "queue", c.queue)
	}
	// What was not claimed goes back to its queue. A message that is put
	// back this way does not count as a failed delivery; one that is still
	// unacknowledged when the channel closes does.
	if !c.ch.IsClosed() {
		_ = c.ch.Nack(0, true, true)
		_ = c.ch.Close()
	}
	return cause
}

// channelClosed says that the channel is gone, with the reason when the
// client gave one.
func (c *consumer) channelClosed() error {
	select {
	case reason := <-c.closed:
		if reason != nil {
			return fmt.Errorf("the AMQP channel of the consumer of %s was closed: %w", c.queue, reason)
		}
	default:
	}
	return fmt.Errorf("the AMQP channel of the consumer of %s was closed", c.queue)
}

// handle takes one message through the six steps.
func (c *consumer) handle(ctx context.Context, d amqp.Delivery) {
	w := c.w
	var m delivery.Message
	if err := json.Unmarshal(d.Body, &m); err != nil {
		// Not a message a worker can read, and it will not become one. The
		// broker puts a rejected message into the dead letter queue.
		w.log.Error("a message that cannot be read goes to the dead letter queue", "queue", c.queue, "error", err)
		if err := d.Reject(false); err != nil {
			w.log.Warn("a message could not be rejected", "queue", c.queue, "error", err)
		}
		return
	}
	for ctx.Err() == nil {
		// 1. Look, without a lock. A stale message is dropped here and takes
		// no turn at the rate limit.
		// With a time limit, like every other question to the database: a look
		// that gets no answer would keep its handler and its connection.
		looking, done := context.WithTimeout(ctx, w.cfg.Write)
		stale, missing, err := delivery.Look(looking, w.db, m)
		done()
		if err != nil {
			c.failed(ctx, "look at the row", m, err)
			continue
		}
		if stale {
			c.drop(d, m, missing)
			return
		}

		// 2. A turn at the rate limit, before the claim: a worker that dies
		// while it waits here has claimed nothing, so nobody has to wonder
		// whether it called.
		if err := c.limit.wait(ctx); err != nil {
			return
		}

		// 3. Claim: one short transaction that reads the row again, locked,
		// and with it consent, the pause of the channel and the time the row
		// is due.
		// Once it has begun, a stop does not end it. A claim that
		// PostgreSQL commits while the worker gives up on it would leave a
		// row that is claimed and never called.
		claiming, done := context.WithTimeout(context.WithoutCancel(ctx), w.cfg.Write)
		claim, err := delivery.ClaimDelivery(claiming, w.db, m, w.now())
		done()
		if err != nil {
			// Also when the claim was written and only its answer was lost:
			// the next look finds the row taken, and the sweeper ends an
			// attempt that made no call.
			c.failed(ctx, "claim the row", m, err)
			continue
		}
		switch claim.Outcome {
		case delivery.Stale:
			c.drop(d, m, claim.Missing)
			return
		case delivery.Closed:
			// The row was skipped: the address can no longer be used.
			c.ack(d, m)
			return
		case delivery.Wait:
			// The message stays unacknowledged while the worker waits, and
			// then it looks again.
			if claim.Early {
				w.early.Add(1)
				w.log.Warn("a message arrived before its row was due", "delivery", m.DeliveryID, "attempt", m.AttemptNo, "early", claim.Until.Sub(w.now()))
			}
			if sleep(ctx, claim.Until.Sub(w.now())) != nil {
				return
			}
		case delivery.Claimed:
			// 4 and 5. The call and its result.
			c.call(ctx, m, claim)
			// 6. Acknowledge, after the result is committed.
			c.ack(d, m)
			return
		default:
			c.failed(ctx, "claim the row", m, fmt.Errorf("a claim that ended as %q", claim.Outcome))
		}
	}
	// The worker stops, and this message was not claimed: it is not
	// acknowledged, and goes back to its queue.
}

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
		// A 429 is about the channel, not about this message: the channel
		// is paused for as long as the provider asked. That is written
		// apart from the result, and also when the lease is lost by now,
		// or a 429 that comes late would lose the pause.
		// It does not depend on the lease either: it is tried for as long
		// as the pause would last.
		until := answered.Add(result.RetryAfter)
		c.persist(ctx, until, "pause the channel", m, func(ctx context.Context) error {
			return delivery.PauseChannel(ctx, w.db, claim.Channel, until)
		})
	}
	// The result is the holder's to write while the lease lasts. After that
	// the sweeper owns the row.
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
