package relay_test

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
)

// lossy is a connection from which the test takes frames of the broker away.
type lossy struct {
	net.Conn
	r io.Reader
}

func (l lossy) Read(p []byte) (int, error) { return l.r.Read(p) }

// withoutTheFirstConfirmation connects to the virtual host of the bench
// through a filter that drops the broker's confirmation of the first message
// that is published, once. The broker may confirm several messages with one
// frame; the filter makes one frame for each of them, so that the message
// whose confirmation is dropped is not confirmed by the next one. It also
// counts the AMQP channels that are opened on the connection.
func (b *bench) withoutTheFirstConfirmation() (*amqp.Connection, *atomic.Int32) {
	b.t.Helper()
	var dropped atomic.Bool
	opened := &atomic.Int32{}
	dial := func(network, address string) (net.Conn, error) {
		real, err := net.Dial(network, address)
		if err != nil {
			return nil, err
		}
		r, w := io.Pipe()
		go func() {
			confirmed := map[uint16]map[uint64]bool{} // the tags of each AMQP channel
			for {
				// A frame: its kind, its channel, the length of what follows,
				// and one byte that ends it.
				frame := make([]byte, 7)
				if _, err := io.ReadFull(real, frame); err != nil {
					_ = w.CloseWithError(err)
					return
				}
				rest := make([]byte, int(binary.BigEndian.Uint32(frame[3:]))+1)
				if _, err := io.ReadFull(real, rest); err != nil {
					_ = w.CloseWithError(err)
					return
				}
				// channel.open-ok is class 20, method 11.
				on := binary.BigEndian.Uint16(frame[1:])
				if frame[0] == 1 && len(rest) >= 4 && binary.BigEndian.Uint32(rest) == 20<<16|11 {
					opened.Add(1)
					confirmed[on] = map[uint64]bool{} // its tags begin at 1 again
				}
				// basic.ack is class 60, method 80, then the delivery tag
				// and the bit "and all before it".
				if frame[0] == 1 && len(rest) == 14 && binary.BigEndian.Uint32(rest) == 60<<16|80 {
					last := binary.BigEndian.Uint64(rest[4:])
					first := last
					if rest[12]&1 == 1 {
						first = 1
					}
					rest[12] = 0
					for tag := first; tag <= last; tag++ {
						if confirmed[on][tag] {
							continue
						}
						confirmed[on][tag] = true
						if tag == 1 && dropped.CompareAndSwap(false, true) {
							continue
						}
						binary.BigEndian.PutUint64(rest[4:], tag)
						if _, err := w.Write(append(slices.Clone(frame), rest...)); err != nil {
							return
						}
					}
					continue
				}
				if _, err := w.Write(append(frame, rest...)); err != nil {
					return
				}
			}
		}()
		return lossy{real, r}, nil
	}
	conn, err := amqp.DialConfig(b.vhost, amqp.Config{Locale: "en_US", Dial: dial})
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = conn.Close() })
	return conn, opened
}

// The confirmation of one message does not come. Its row stays, and the row
// behind it, which the broker did confirm, is marked: one queue that is slow
// must not make the relay publish the messages of the others again and
// again. The next round publishes the row that stayed, on a new channel:
// what the old one still owes, a confirmation or a return, must not turn up
// in a later round and be taken for something of that round.
func TestALateConfirmationKeepsOnlyItsOwnRow(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	rows := b.unpublished()
	conn, opened := b.withoutTheFirstConfirmation()
	r, err := relay.New(conn, relay.Batch, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if n := opened.Load(); n != 1 {
		t.Fatalf("a new relay has opened %d channels, want 1", n)
	}
	if round := b.once(r); round != (relay.Round{Taken: 2, Published: 1}) {
		t.Fatalf("the round with one confirmation missing: %+v, want the confirmed row marked", round)
	}
	if left := b.unpublished(); len(left) != 1 || left[0] != rows[0] {
		t.Fatalf("rows %v are unpublished, want the first, %d", left, rows[0])
	}
	if round := b.once(r); round != (relay.Round{Taken: 1, Published: 1}) {
		t.Errorf("the next round: %+v, want the row that stayed published", round)
	}
	if n := opened.Load(); n != 2 {
		t.Errorf("after a round that missed a confirmation %d channels were opened in all, want a second one for the next round", n)
	}
	b.approve()
	if round := b.once(r); round != (relay.Round{Taken: 2, Published: 2}) {
		t.Errorf("a round after that: %+v", round)
	}
	if n := opened.Load(); n != 2 {
		t.Errorf("a round with all its confirmations opened a channel: %d in all", n)
	}
	// The row that stayed was published twice: the broker had its message
	// the first time too, only the confirmation was lost. Both copies ask
	// for the same attempt, which is what the rule about stale messages is
	// for.
	queue := b.consume(broker.SendQueue(broker.SMS))
	for copy := 1; copy <= 2; copy++ {
		if _, m := b.next(queue, promptly); m.DeliveryID != sms || m.AttemptNo != 1 {
			t.Errorf("copy %d asks for %+v", copy, m)
		}
	}
}

// failingMark is a database in which the first try to mark rows fails.
type failingMark struct {
	relay.DB
	failed *atomic.Bool
}

func (f failingMark) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := f.DB.Begin(ctx)
	return failingTx{tx, f.failed}, err
}

type failingTx struct {
	pgx.Tx
	failed *atomic.Bool
}

func (f failingTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if f.failed.CompareAndSwap(false, true) {
		return pgconn.CommandTag{}, errors.New("the database does not answer")
	}
	return f.Tx.Exec(ctx, sql, args...)
}

// A round misses a confirmation and then cannot mark its rows either. The
// channel is replaced all the same, before the next round publishes: what it
// still owes does not depend on what the database did.
func TestAChannelIsReplacedAlsoWhenTheRoundFailed(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	b.approve()
	conn, opened := b.withoutTheFirstConfirmation()
	r, err := relay.New(conn, relay.Batch, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	db := failingMark{b.db, &atomic.Bool{}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if round, err := r.Once(ctx, db); err == nil || round.Published != 0 {
		t.Fatalf("the round whose mark fails: %+v, %v; want an error", round, err)
	}
	if round, err := r.Once(ctx, db); err != nil || round != (relay.Round{Taken: 2, Published: 2}) {
		t.Errorf("the next round: %+v, %v; want both rows published", round, err)
	}
	if n := opened.Load(); n != 2 {
		t.Errorf("%d channels were opened in all, want a second one after the round that missed a confirmation", n)
	}
}

// The caller gives up while a round waits for its confirmations. The channel
// still owes them, and whatever comes back for a message of that round:
// the next round, with another caller, goes out on a new channel.
func TestAChannelIsReplacedAfterARoundItsCallerGaveUp(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	b.approve()
	conn, opened := b.withoutTheFirstConfirmation()
	r, err := relay.New(conn, relay.Batch, relay.ConfirmWait)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if round, err := r.Once(short, b.db); !errors.Is(err, context.DeadlineExceeded) || round.Published != 0 {
		t.Fatalf("a round whose caller gives up: %+v, %v", round, err)
	}
	if round := b.once(r); round != (relay.Round{Taken: 2, Published: 2}) {
		t.Errorf("the next round: %+v, want both rows published", round)
	}
	if n := opened.Load(); n != 2 {
		t.Errorf("%d channels were opened in all, want a second one after the round that was given up", n)
	}
}

// A broker that confirms nothing and answers nothing: the relay cannot get
// a new channel either, and ends. Without a limit it would wait in the
// closing of the old channel for as long as the broker is silent, and a stop
// would not reach it. The rows are few and small: they fit into the buffers
// between the two, so no write runs into its own limit.
func TestTheRelayEndsWhenTheBrokerNoLongerAnswers(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	address, deaf, hangUp := testbroker.Deaf(t, b.vhost)
	conn, err := broker.Dial(address)
	if err != nil {
		t.Fatal(err)
	}
	// First the stand-in hangs up, then the connection is closed: closing
	// first would wait for an answer of its own.
	defer func() { _ = conn.Close() }()
	defer hangUp()
	r, err := relay.New(conn, relay.Batch, 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	b.approve()
	if round := b.once(r); round != (relay.Round{Taken: 2, Published: 2}) {
		t.Fatalf("a round while the broker answers: %+v", round)
	}

	deaf.Store(true)
	time.Sleep(100 * time.Millisecond)
	b.approve()
	done := b.run(context.Background(), r, short, quiet)
	if err := ended(t, done, 10*time.Second); !errors.Is(err, relay.ErrSilent) {
		t.Errorf("the relay ended with %v, want the error of a broker that does not answer", err)
	}
	if left := b.unpublished(); len(left) != 2 {
		t.Errorf("rows %v are unpublished, want the two the broker never confirmed", left)
	}
}
