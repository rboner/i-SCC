package testbroker

import (
	"errors"
	"io"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Deaf puts a stand-in between a client and the broker at amqpURL. It passes
// on what the broker says, and what the client says until it is made deaf:
// from then on it reads nothing from the client, as a broker does that is
// short of memory or disk. It returns the URL to connect to, the switch, and
// a function that ends the stand-in and every connection through it, which
// also ends a write of a client that waits. Any number of connections can go
// through it, and the switch is for all of them.
//
// The switch works within a few hundredths of a second. A test waits that
// long after it has set it.
func Deaf(t *testing.T, amqpURL string) (address string, deaf *atomic.Bool, hangUp func()) {
	t.Helper()
	u, err := url.Parse(amqpURL)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &standIn{broker: u.Host, closed: make(chan struct{})}
	hangUp = sync.OnceFunc(func() {
		close(s.closed)
		_ = listener.Close()
	})
	t.Cleanup(hangUp)
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(client)
		}
	}()
	u.Host = listener.Addr().String()
	return u.String(), &s.deaf, hangUp
}

// standIn stands between the clients and the broker.
type standIn struct {
	broker string // the address of the real one
	deaf   atomic.Bool
	closed chan struct{}
}

// serve connects one client with the broker.
func (s *standIn) serve(client net.Conn) {
	server, err := net.Dial("tcp", s.broker)
	if err != nil {
		_ = client.Close()
		return
	}
	go func() {
		<-s.closed
		_ = client.Close()
		_ = server.Close()
	}()
	go func() { _, _ = io.Copy(client, server) }()
	buf := make([]byte, 32<<10)
	for s.listens() {
		// A read that does not wait for long, so that the switch is seen.
		_ = client.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		n, err := client.Read(buf)
		if n > 0 {
			if _, err := server.Write(buf[:n]); err != nil {
				return
			}
		}
		// A read that only ran into its limit is tried again.
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			continue
		}
		if err != nil {
			return
		}
	}
}

// listens waits for as long as the stand-in is deaf, and is false when it is
// closed meanwhile.
func (s *standIn) listens() bool {
	for s.deaf.Load() {
		select {
		case <-s.closed:
			return false
		case <-time.After(10 * time.Millisecond):
		}
	}
	return true
}
