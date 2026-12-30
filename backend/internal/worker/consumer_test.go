package worker

import (
	"strings"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
)

// When a queue is gone the broker cancels its consumer. The worker cannot go
// on as if nothing had happened: it ends, with an error, and at once, also
// while a handler of that consumer waits for a paused channel.
func TestTheWorkerEndsWhenTheBrokerCancelsAConsumer(t *testing.T) {
	b := start(t)
	queue := broker.RetryQueue(broker.Email)
	b.waiting(queue, broker.Email)
	w := b.run(quick(), nil)
	eventually(t, 5*time.Second, "a handler holds the message", func() bool { return b.ready(queue) == 0 })
	if _, err := b.ch.QueueDelete(queue, false, false, false); err != nil {
		t.Fatal(err)
	}
	err := w.ended(10 * time.Second)
	if err == nil || !strings.Contains(err.Error(), "the broker cancelled the consumer of "+queue) {
		t.Errorf("the worker ended with %v, want an error that names the queue", err)
	}
}

// A queue is missing when the worker starts. It does not run with the
// consumers it could start: it ends with the error, and what those had been
// given by the broker goes back to its queue.
func TestAWorkerThatCannotReadAQueueDoesNotStart(t *testing.T) {
	b := start(t)
	b.approve()
	b.flush()
	if _, err := b.ch.QueueDelete(broker.RetryQueue(broker.Email), false, false, false); err != nil {
		t.Fatal(err)
	}
	w := b.run(quick(), nil)
	err := w.ended(10 * time.Second)
	if err == nil || !strings.Contains(err.Error(), broker.RetryQueue(broker.Email)) {
		t.Errorf("the worker ended with %v, want an error that names the queue it cannot read", err)
	}
	for _, queue := range []string{broker.SendQueue(broker.SMS), broker.SendQueue(broker.Email)} {
		eventually(t, 5*time.Second, "the message of "+queue+" is in its queue", func() bool { return b.ready(queue) == 1 })
	}
	if n := b.provider.count(); n != 0 {
		t.Errorf("the provider got %d calls from a worker that did not start", n)
	}
}

// Without its connection the worker ends, with an error, also while a handler
// waits.
func TestTheWorkerEndsWhenItsConnectionIsClosed(t *testing.T) {
	b := start(t)
	queue := broker.SendQueue(broker.SMS)
	b.waiting(queue, broker.SMS)
	w := b.run(quick(), nil)
	eventually(t, 5*time.Second, "a handler holds the message", func() bool { return b.ready(queue) == 0 })
	b.reading()
	if err := w.conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.ended(10 * time.Second); err == nil || !strings.Contains(err.Error(), "was closed") {
		t.Errorf("the worker ended with %v, want the error of a closed channel", err)
	}
	eventually(t, 5*time.Second, "the message is back in its queue", func() bool { return b.ready(queue) == 1 })
}

// The broker closes the connection itself, as it does after a restart, or
// when a consumer kept a message for half an hour. The worker ends, and its
// error has what the broker said, for whoever reads the log.
func TestTheWorkerEndsWithTheReasonOfTheBroker(t *testing.T) {
	b := start(t)
	w := b.run(quick(), nil)
	b.reading()
	// The connection of the test and the connection of the worker.
	testbroker.Drop(t, b.vhost, 2, "the test closes it")
	if err := w.ended(10 * time.Second); err == nil || !strings.Contains(err.Error(), "was closed") || !strings.Contains(err.Error(), "the test closes it") {
		t.Errorf("the worker ended with %v, want the error of a closed channel with the reason of the broker", err)
	}
}
