package broker_test

import (
	"context"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
)

// The client sets no time limit on a write. When the broker stops reading, a
// publish waits in its write, with the lock of the connection, for as long as
// that lasts, and a process that is told to stop does not stop. A connection
// of Dial gives up after its limit.
func TestAWriteToABrokerThatDoesNotReadEnds(t *testing.T) {
	address, deaf, hangUp := testbroker.Deaf(t, testbroker.New(t))
	conn, err := broker.DialWithin(address, 300*time.Millisecond)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// In this order when the test ends: first the stand-in hangs up, which
	// ends a write that still waits, and then the connection is closed.
	// Closing first would wait behind that write for ever.
	defer func() { _ = conn.Close() }()
	defer hangUp()
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	// The connection works as any other while the broker reads.
	if err := ch.Confirm(false); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// To the default exchange with a key that no queue has: the broker drops
	// these messages.
	confirmation, err := ch.PublishWithDeferredConfirmWithContext(ctx, "", "nobody", false, false, amqp.Publishing{Body: []byte("one")})
	if err != nil {
		t.Fatal(err)
	}
	limit, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if acked, err := confirmation.WaitContext(limit); err != nil || !acked {
		t.Fatalf("a message on a connection of Dial: confirmed %v, %v", acked, err)
	}

	deaf.Store(true)
	done := make(chan error, 1)
	go func() {
		// Far more than the buffers between the two can hold.
		body := make([]byte, 256<<10)
		for range 2000 {
			if err := ch.PublishWithContext(ctx, "", "nobody", false, false, amqp.Publishing{Body: body}); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("every write went through although nobody read")
		}
	case <-time.After(15 * time.Second):
		t.Error("a write to a broker that does not read did not end")
	}
	if !conn.IsClosed() {
		// The client closes the connection a moment after the write failed.
		time.Sleep(time.Second)
		if !conn.IsClosed() {
			t.Error("the connection is still open after a write ran into its limit")
		}
	}
}
