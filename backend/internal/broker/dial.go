package broker

import (
	"net"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// WriteTimeout is how long one write to the broker may take.
const WriteTimeout = 10 * time.Second

// connectTimeout is the client's own default for the connection and the
// handshake.
const connectTimeout = 30 * time.Second

// Dial connects to the broker, and gives every write a time limit.
//
// The client sets none. A broker that is short of memory or disk stops
// reading from the connections that publish, and a publish then waits in its
// write for as long as that lasts. It holds the lock of the connection while
// it waits, so nothing else gets through either, not even the closing of the
// connection, and a process that is told to stop does not. With a limit the
// write fails, and the client closes the connection.
func Dial(url string) (*amqp.Connection, error) {
	return DialWithin(url, WriteTimeout)
}

// DialWithin is Dial with a limit of the caller's choice, for a test.
func DialWithin(url string, write time.Duration) (*amqp.Connection, error) {
	dial := amqp.DefaultDial(connectTimeout)
	return amqp.DialConfig(url, amqp.Config{
		// As amqp.Dial sets it.
		Locale: "en_US",
		Dial: func(network, address string) (net.Conn, error) {
			conn, err := dial(network, address)
			if err != nil {
				return nil, err
			}
			return &limited{Conn: conn, write: write}, nil
		},
	})
}

// limited is a connection whose writes each have a time limit.
type limited struct {
	net.Conn
	write time.Duration
}

func (l *limited) Write(p []byte) (int, error) {
	if err := l.SetWriteDeadline(time.Now().Add(l.write)); err != nil {
		return 0, err
	}
	return l.Conn.Write(p)
}
