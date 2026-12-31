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
	writeToADeafBroker(t, 5*time.Second, func(address string) (*amqp.Connection, error) {
		return broker.DialWithin(address, 300*time.Millisecond)
	})
}

// The same through Dial, the door every command uses, with the limit it
// really has: a Dial without a limit would pass the test above.
func TestDialGivesAWriteItsLimit(t *testing.T) {
	writeToADeafBroker(t, broker.WriteTimeout+5*time.Second, broker.Dial)
}

// writeToADeafBroker connects, sees one message through, and then publishes
// to a broker that has stopped reading. The write has to end within the time
// it is given, and the connection has to be closed afterwards.
func writeToADeafBroker(t *testing.T, within time.Duration, dial func(address string) (*amqp.Connection, error)) {
	t.Helper()
	address, deaf, hangUp := testbroker.Deaf(t, testbroker.New(t))
	conn, err := dial(address)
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
	case <-time.After(within):
		t.Errorf("a write to a broker that does not read did not end within %v", within)
	}
	if !conn.IsClosed() {
		// The client closes the connection a moment after the write failed.
		time.Sleep(time.Second)
		if !conn.IsClosed() {
			t.Error("the connection is still open after a write ran into its limit")
		}
	}
}
