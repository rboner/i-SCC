package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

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
	c := &consumer{w: w, queue: queue, handlers: handlers, limit: limit, gate: gate, ch: ch}
	if err := c.consume(); err != nil {
		_ = ch.Close()
		return nil, err
	}
	return c, nil
}

// consume asks the broker for the messages of the queue.
func (c *consumer) consume() error {
	// One unacknowledged message for each handler: the broker sends the next
	// one when a handler has acknowledged its last.
	if err := c.ch.Qos(c.handlers, 0, false); err != nil {
		return fmt.Errorf("set how many messages of %s are in work: %w", c.queue, err)
	}
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		return fmt.Errorf("make a name for the consumer of %s: %w", c.queue, err)
	}
	c.tag = c.queue + "." + hex.EncodeToString(random)
	c.closed = c.ch.NotifyClose(make(chan *amqp.Error, 1))
	c.cancelled = c.ch.NotifyCancel(make(chan string, 1))
	// Acknowledged by hand, after the result is written.
	var err error
	c.deliveries, err = c.ch.Consume(c.queue, c.tag, false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume from %s: %w", c.queue, err)
	}
	return nil
}

// run handles messages until the context ends or the consumer cannot go on,
// and then stops in order.
func (c *consumer) run(ctx context.Context) error {
	// work is over when the worker is told to stop, and when this consumer
	// cannot go on. It ends what is not claimed yet, and never a call that
	// is on its way.
	work, stop := context.WithCancel(ctx)
	defer stop()
	idle := c.startHandlers(work)
	cause := c.untilItEnds(ctx)
	stop()
	c.windUp(idle)
	return cause
}

// startHandlers returns a channel that is closed when every handler has gone
// home.
func (c *consumer) startHandlers(work context.Context) (idle <-chan struct{}) {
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
	gone := make(chan struct{})
	go func() {
		handlers.Wait()
		close(gone)
	}()
	return gone
}

// untilItEnds waits until the context ends, and then returns nil, or until the
// consumer cannot go on. It does not look at the handlers: one can wait for a
// paused channel for a long time, and the consumer has to notice at once that
// it cannot go on.
func (c *consumer) untilItEnds(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return nil
	case _, cancelled := <-c.cancelled:
		// The broker cancels a consumer when its queue is deleted, for
		// example. And when the AMQP channel is closed, the client ends this
		// stream without a value; the reason, if there is one, has then been
		// put into the other stream.
		if !cancelled {
			return c.channelClosed()
		}
		return fmt.Errorf("the broker cancelled the consumer of %s", c.queue)
	}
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

// windUp takes no new message, gives the calls on their way the time to write
// their results, and puts back what was not claimed.
func (c *consumer) windUp(idle <-chan struct{}) {
	// The broker stops sending, and the client then ends the stream of
	// messages, which lets the handlers that are free go home.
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
	// A message that is put back this way does not count as a failed
	// delivery; one that is still unacknowledged when the channel closes does.
	if !c.ch.IsClosed() {
		_ = c.ch.Nack(0, true, true)
		_ = c.ch.Close()
	}
}
