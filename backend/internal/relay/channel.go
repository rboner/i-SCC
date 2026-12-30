package relay

import (
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// channel is an AMQP channel of the relay with what it reports.
type channel struct {
	ch      *amqp.Channel
	returns chan amqp.Return
	closed  chan *amqp.Error
}

// open opens a channel with publisher confirms. It changes nothing in the
// relay, so that renew can run it aside.
func (r *Relay) open() (channel, error) {
	ch, err := r.conn.Channel()
	if err != nil {
		return channel{}, fmt.Errorf("open an AMQP channel for the relay: %w", err)
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		return channel{}, fmt.Errorf("switch on publisher confirms: %w", err)
	}
	// The client hands over a returned message while it reads from the
	// connection. With no room it waits five seconds and then drops the
	// return, and the confirmation behind it would mark a row that no queue
	// took. So there is room for every message of a round, and no return of
	// an earlier round is ever left in here: see renew.
	return channel{
		ch:      ch,
		returns: ch.NotifyReturn(make(chan amqp.Return, r.batch)),
		closed:  ch.NotifyClose(make(chan *amqp.Error, 1)),
	}, nil
}

// renew replaces a channel that still owes something, a confirmation or a
// return, which must not turn up in a later round. A new channel owes
// nothing.
//
// To close a channel and to open one, the client asks the broker and waits
// for its answer, without a time limit. A broker that confirms nothing may
// answer nothing either, so both run aside, and renew gives up after the
// wait of a round with ErrSilent.
func (r *Relay) renew() error {
	old := r.ch
	type result struct {
		channel
		err error
	}
	opened := make(chan result, 1)
	go func() {
		_ = old.Close()
		c, err := r.open()
		opened <- result{c, err}
	}()
	limit := time.NewTimer(r.wait)
	defer limit.Stop()
	select {
	case o := <-opened:
		if o.err != nil {
			return o.err
		}
		r.channel, r.stale = o.channel, false
		return nil
	case <-limit.C:
		return fmt.Errorf("%w: no new channel for the relay within %v", ErrSilent, r.wait)
	}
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
