package broker_test

import (
	"context"
	"io"
	"net"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// deafBroker stands between a client and the test broker. It passes on what
// the broker says, and what the client says until it is made deaf: from then
// on it reads nothing from the client, as a broker does that is short of
// memory. It returns the URL to connect to, the switch, and a function that
// ends the stand-in and every connection through it.
func deafBroker(t *testing.T) (address string, deaf *atomic.Bool, hangUp func()) {
	t.Helper()
	target := os.Getenv("TEST_AMQP_URL")
	if target == "" {
		t.Fatal("TEST_AMQP_URL is not set. These tests need a real RabbitMQ; `make test` starts one.")
	}
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	real := u.Host // of the broker; u gets the address of this stand-in below
	deaf = &atomic.Bool{}
	closed := make(chan struct{})
	var once sync.Once
	hangUp = func() {
		once.Do(func() {
			close(closed)
			_ = listener.Close()
		})
	}
	t.Cleanup(hangUp)
	go func() {
		client, err := listener.Accept()
		if err != nil {
			return
		}
		server, err := net.Dial("tcp", real)
		if err != nil {
			_ = client.Close()
			return
		}
		go func() {
			// Ends the client's side too, and with it a write that waits.
			<-closed
			_ = client.Close()
			_ = server.Close()
		}()
		go func() { _, _ = io.Copy(client, server) }()
		buf := make([]byte, 32<<10)
		for {
			for deaf.Load() {
				select {
				case <-closed:
					return
				case <-time.After(10 * time.Millisecond):
				}
			}
			n, err := client.Read(buf)
			if err != nil {
				return
			}
			if _, err := server.Write(buf[:n]); err != nil {
				return
			}
		}
	}()
	u.Host = listener.Addr().String()
	return u.String(), deaf, hangUp
}

// The client sets no time limit on a write. When the broker stops reading, a
// publish waits in its write, with the lock of the connection, for as long as
// that lasts, and a process that is told to stop does not stop. A connection
// of Dial gives up after its limit.
func TestAWriteToABrokerThatDoesNotReadEnds(t *testing.T) {
	address, deaf, hangUp := deafBroker(t)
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
	// these messages, and no other test sees them.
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
