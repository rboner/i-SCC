package relay_test

// These tests run against a real RabbitMQ and a real PostgreSQL, the ones
// `make test` starts. Each test has a virtual host and a database of its own.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// promptly is how long a test waits for a message that has to come. It is
// long because it only ends a test that fails: a broker on a busy disk once
// took more than a second. That a message does not come too early is checked
// by itself.
const promptly = 10 * time.Second

const (
	phone = "905321110001"
	mail  = "one@example.com"
)

// bench is a migrated database with one customer who can be reached on both
// channels, and a virtual host with the queues of the project.
type bench struct {
	t     *testing.T
	db    *pgx.Conn
	url   string // of the database
	vhost string // the URL of the virtual host
	conn  *amqp.Connection
	ch    *amqp.Channel // for what the test itself declares and reads
	relay *relay.Relay
}

func start(t *testing.T, batch int, wait time.Duration) *bench {
	t.Helper()
	ctx := context.Background()
	b := &bench{t: t, url: testdb.New(t)}
	b.db = testdb.Connect(t, b.url)
	if err := store.Migrate(ctx, b.db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	b.exec("insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email) values (1, 'Test', '1990-01-01', 'tr', 'standard', $1, $2)", phone, mail)
	b.exec("insert into channel_consents (channel, address, allowed) values ('sms', $1, true), ('email', $2, true)", phone, mail)

	b.vhost = testbroker.New(t)
	b.conn = testbroker.Dial(t, b.vhost)
	b.ch = b.channel()
	if err := broker.Declare(b.ch); err != nil {
		t.Fatalf("declare the topology: %v", err)
	}
	b.relay = b.newRelay(batch, wait)
	return b
}

func (b *bench) channel() *amqp.Channel {
	b.t.Helper()
	ch, err := b.conn.Channel()
	if err != nil {
		b.t.Fatalf("open an AMQP channel: %v", err)
	}
	return ch
}

// newRelay returns a relay on the connection of the bench.
func (b *bench) newRelay(batch int, wait time.Duration) *relay.Relay {
	b.t.Helper()
	r, err := relay.New(b.conn, batch, wait)
	if err != nil {
		b.t.Fatal(err)
	}
	return r
}

func (b *bench) exec(sql string, args ...any) {
	b.t.Helper()
	if _, err := b.db.Exec(context.Background(), sql, args...); err != nil {
		b.t.Fatalf("%s: %v", sql, err)
	}
}

// approve makes a campaign and enqueues it for the customer's two addresses.
// It returns the ids of the SMS and of the e-mail. Two rows of the outbox
// come with them, the SMS first.
func (b *bench) approve() (sms, email string) {
	b.t.Helper()
	ctx := context.Background()
	var campaign int64
	if err := b.db.QueryRow(ctx, "insert into campaigns (brief, status) values ('brief', 'draft') returning id").Scan(&campaign); err != nil {
		b.t.Fatal(err)
	}
	tx, err := b.db.Begin(ctx)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	recipients := []delivery.Recipient{
		{CustomerID: 1, Channel: broker.SMS, Address: phone, Body: "hello"},
		{CustomerID: 1, Channel: broker.Email, Address: mail, Subject: "Offer", Body: "hello"},
	}
	if err := delivery.Enqueue(ctx, tx, campaign, recipients, time.Now()); err != nil {
		b.t.Fatalf("enqueue: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		b.t.Fatal(err)
	}
	for channel, id := range map[string]*string{broker.SMS: &sms, broker.Email: &email} {
		if err := b.db.QueryRow(ctx, "select id::text from deliveries where campaign_id = $1 and channel = $2", campaign, channel).Scan(id); err != nil {
			b.t.Fatal(err)
		}
	}
	return sms, email
}

// once runs one round and fails the test when the round fails.
func (b *bench) once(r *relay.Relay) relay.Round {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	round, err := r.Once(ctx, b.db)
	if err != nil {
		b.t.Fatalf("a round of the relay: %v", err)
	}
	return round
}

// unpublished returns the ids of the rows the relay has not marked, oldest
// first.
func (b *bench) unpublished() []int64 {
	b.t.Helper()
	rows, err := b.db.Query(context.Background(), "select id from outbox where published_at is null order by id")
	if err != nil {
		b.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		b.t.Fatal(err)
	}
	return ids
}

func (b *bench) consume(queue string) <-chan amqp.Delivery {
	b.t.Helper()
	deliveries, err := b.ch.Consume(queue, "", false, false, false, false, nil)
	if err != nil {
		b.t.Fatalf("consume from %s: %v", queue, err)
	}
	return deliveries
}

// next waits for a message, acknowledges it and returns it with what it asks
// for.
func (b *bench) next(deliveries <-chan amqp.Delivery, within time.Duration) (amqp.Delivery, delivery.Message) {
	b.t.Helper()
	select {
	case d, open := <-deliveries:
		if !open {
			b.t.Fatal("the consumer was closed")
		}
		if err := d.Ack(false); err != nil {
			b.t.Fatalf("acknowledge: %v", err)
		}
		var m delivery.Message
		if err := json.Unmarshal(d.Body, &m); err != nil {
			b.t.Fatalf("the message %q is not what a worker reads: %v", d.Body, err)
		}
		return d, m
	case <-time.After(within):
		b.t.Fatalf("no message within %v", within)
	}
	return amqp.Delivery{}, delivery.Message{}
}

func (b *bench) nothing(deliveries <-chan amqp.Delivery, what string) {
	b.t.Helper()
	select {
	case d := <-deliveries:
		b.t.Errorf("%s: a message arrived, %q", what, d.Body)
	case <-time.After(300 * time.Millisecond):
	}
}

// The message of an approval goes to the queue of its channel, as a message
// that survives a restart of the broker, and the row is marked. A second
// round finds nothing to do.
func TestTheOutboxReachesTheQueues(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, email := b.approve()
	rows := b.unpublished()
	if len(rows) != 2 {
		t.Fatalf("the approval left %d rows in the outbox, want 2", len(rows))
	}
	if round := b.once(b.relay); round != (relay.Round{Taken: 2, Published: 2}) {
		t.Fatalf("the round: %+v, want two rows taken and published", round)
	}
	if left := b.unpublished(); len(left) != 0 {
		t.Errorf("rows %v are not marked as published", left)
	}

	for i, want := range []delivery.Message{
		{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 1},
		{DeliveryID: email, Channel: broker.Email, AttemptNo: 1},
	} {
		queue := b.consume(broker.SendQueue(want.Channel))
		d, got := b.next(queue, promptly)
		if got != want {
			t.Errorf("%s: the message asks for %+v, want %+v", want.Channel, got, want)
		}
		if d.DeliveryMode != amqp.Persistent || d.MessageId != strconv.FormatInt(rows[i], 10) || d.ContentType != "application/json" {
			t.Errorf("%s: delivery mode %d, message id %q, content type %q; want a persistent JSON message with the id of row %d",
				want.Channel, d.DeliveryMode, d.MessageId, d.ContentType, rows[i])
		}
		if _, held := d.Headers[broker.DeliveryTimeHeader]; held {
			t.Errorf("%s: a first attempt carries a delivery time", want.Channel)
		}
		if round := b.once(b.relay); round != (relay.Round{}) {
			t.Errorf("a round with nothing to do: %+v", round)
		}
		b.nothing(queue, "after a second round")
	}
}

// A repeat is published at once and held by the broker until the row is due.
// The relay does not wait for that moment itself.
func TestARepeatIsHeldByTheBroker(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	ctx := context.Background()
	sms, _ := b.approve()
	b.once(b.relay)

	// The first call fails, and the repeat is due two seconds later.
	now := time.Now()
	claim, err := delivery.ClaimDelivery(ctx, b.db, delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 1}, now)
	if err != nil || claim.Outcome != delivery.Claimed {
		t.Fatalf("claim: %+v, %v", claim, err)
	}
	longest := delivery.Backoff{Unit: time.Second, Random: func() float64 { return 1 }}
	if _, err := delivery.Finish(ctx, b.db, sms, claim.Token, delivery.Result{Kind: delivery.Retryable, Error: "503"}, now, longest); err != nil {
		t.Fatal(err)
	}
	var due time.Time
	if err := b.db.QueryRow(ctx, "select next_attempt_at from deliveries where id = $1", sms).Scan(&due); err != nil {
		t.Fatal(err)
	}
	if wait := due.Sub(now); wait < 1900*time.Millisecond || wait > 2100*time.Millisecond {
		t.Fatalf("the repeat is due %v after the call, want two seconds", wait)
	}

	queue := b.consume(broker.RetryQueue(broker.SMS))
	if round := b.once(b.relay); round != (relay.Round{Taken: 1, Published: 1}) {
		t.Fatalf("the round with the repeat: %+v", round)
	}
	if left := b.unpublished(); len(left) != 0 {
		t.Errorf("the relay kept the repeat to itself: rows %v are not published", left)
	}
	if time.Now().After(due) {
		t.Fatal("the round took longer than the wait, so the test shows nothing")
	}
	d, m := b.next(queue, time.Until(due)+promptly)
	// The broker's clock is not exactly this one: in the first proof of
	// internal/broker a message has arrived up to 25 ms before its time. A
	// message that was not held at all would be two seconds early.
	if arrived := time.Now(); arrived.Before(due.Add(-100 * time.Millisecond)) {
		t.Errorf("the repeat arrived %v before it was due", due.Sub(arrived))
	}
	if want := (delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 2}); m != want {
		t.Errorf("the repeat asks for %+v, want %+v", m, want)
	}
	// As a 64-bit number: the client cuts a Go int to 32 bits without an
	// error, and the broker would deliver such a message at once.
	if at, ok := d.Headers[broker.DeliveryTimeHeader].(int64); !ok || at != due.UnixMilli() {
		t.Errorf("the delivery time is %v (%T), want the int64 %d", d.Headers[broker.DeliveryTimeHeader], d.Headers[broker.DeliveryTimeHeader], due.UnixMilli())
	}
}

// A message for which no queue is bound comes back. Its row is not marked,
// the round says so with an error of its own, and the other rows of the round
// are published and marked all the same. The row that comes back is the
// oldest of the round: a return is matched by its id, not by its place.
func TestAMessageWithoutAQueueIsNotMarked(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.once(b.relay)
	b.exec("insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, $2, 'send.fax', '{}')", sms, broker.Exchange)
	lost := b.unpublished()
	b.approve()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for i, want := range []relay.Round{{Taken: 3, Published: 2}, {Taken: 1, Published: 0}} {
		round, err := b.relay.Once(ctx, b.db)
		if !errors.Is(err, relay.ErrUnroutable) || !strings.Contains(err.Error(), "send.fax") {
			t.Fatalf("round %d: the error is %v, want one that names the key without a queue", i+1, err)
		}
		if round != want {
			t.Errorf("round %d: %+v, want %+v", i+1, round, want)
		}
		if left := b.unpublished(); len(left) != 1 || left[0] != lost[0] {
			t.Errorf("round %d: rows %v are unpublished, want only row %v", i+1, left, lost)
		}
	}
	b.next(b.consume(broker.SendQueue(broker.SMS)), promptly)
}

// A row that another relay holds at this moment is passed over, without
// waiting for it. Two workers run a relay each.
func TestARowThatAnotherRelayHoldsIsPassedOver(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	b.approve()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	other := testdb.Connect(t, b.url)
	held, err := other.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback(context.Background()) }()
	if _, err := held.Exec(ctx, "select id from outbox where published_at is null for update"); err != nil {
		t.Fatal(err)
	}
	if round, err := b.relay.Once(ctx, b.db); err != nil || round != (relay.Round{}) {
		t.Fatalf("a round while another relay holds the rows: %+v, %v; want nothing taken, and at once", round, err)
	}
	if err := held.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if round := b.once(b.relay); round != (relay.Round{Taken: 2, Published: 2}) {
		t.Errorf("the round after the other relay let go: %+v", round)
	}
}

// A round takes one batch, the oldest rows first.
func TestARoundTakesOneBatchOldestFirst(t *testing.T) {
	b := start(t, 3, relay.ConfirmWait)
	b.approve()
	b.approve()
	rows := b.unpublished()
	if round := b.once(b.relay); round != (relay.Round{Taken: 3, Published: 3, More: true}) {
		t.Fatalf("the first round: %+v, want a batch of three, and more to come", round)
	}
	if left := b.unpublished(); len(left) != 1 || left[0] != rows[3] {
		t.Errorf("rows %v are left, want the newest, %d", left, rows[3])
	}
	if round := b.once(b.relay); round != (relay.Round{Taken: 1, Published: 1}) {
		t.Errorf("the second round: %+v", round)
	}
}

// tiny declares a queue with room for one message and returns a function
// that writes a row of the outbox for it.
//
// The broker does not hold the length of a quorum queue exactly: what is
// published in one go when the queue has room is taken, also beyond the
// limit, and the publishing side hears that the queue is full a moment after
// it is. So a test fills the queue first and looks at later rounds.
func (b *bench) tiny(sms string) (add func()) {
	b.t.Helper()
	args := amqp.Table{"x-queue-type": "quorum", "x-max-length": int32(1), "x-overflow": "reject-publish"}
	if _, err := b.ch.QueueDeclare("tiny", true, false, false, false, args); err != nil {
		b.t.Fatal(err)
	}
	if err := b.ch.QueueBind("tiny", "tiny", broker.Exchange, false, nil); err != nil {
		b.t.Fatal(err)
	}
	return func() {
		b.exec("insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, $2, 'tiny', '{}')", sms, broker.Exchange)
	}
}

// fill publishes rows for the tiny queue until the queue refuses one, which
// then is the only row of the outbox that is not published.
func (b *bench) fill(r *relay.Relay, add func()) {
	b.t.Helper()
	for try := 0; try < 20; try++ {
		add()
		if round := b.once(r); round.Published < round.Taken {
			if left := b.unpublished(); len(left) != 1 {
				b.t.Fatalf("rows %v are unpublished, want the one the queue refused", left)
			}
			return
		}
	}
	b.t.Fatal("the full queue never refused a message")
}

// recorder keeps what the relay logs.
type recorder struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.Write(p)
}

func (r *recorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

func (r *recorder) logger() *slog.Logger { return slog.New(slog.NewTextHandler(r, nil)) }

// eventually waits until a condition holds.
func eventually(t *testing.T, within time.Duration, what string, holds func() bool) {
	t.Helper()
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if holds() {
			return
		}
	}
	t.Fatalf("%s: not within %v", what, within)
}

// run starts Run on a pool of its own and returns what it ends with.
func (b *bench) run(ctx context.Context, r *relay.Relay, idle time.Duration, log *slog.Logger) <-chan error {
	b.t.Helper()
	pool, err := pgxpool.New(context.Background(), b.url)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(pool.Close)
	return b.runOn(ctx, r, pool, idle, log)
}

func (b *bench) runOn(ctx context.Context, r *relay.Relay, db relay.DB, idle time.Duration, log *slog.Logger) <-chan error {
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx, db, idle, log) }()
	return done
}

func ended(t *testing.T, done <-chan error, within time.Duration) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(within):
		t.Fatalf("the relay did not end within %v", within)
	}
	return nil
}

var quiet = slog.New(slog.DiscardHandler)

const short = 20 * time.Millisecond

// A queue that is full refuses the message, and the row stays. That is not an
// error: the relay says so in its log, and publishes the row when there is
// room.
func TestAFullQueueKeepsTheRow(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.once(b.relay)
	b.fill(b.relay, b.tiny(sms))

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var log recorder
	done := b.run(ctx, b.relay, short, log.logger())
	eventually(t, 5*time.Second, "the relay says that the broker did not take a message", func() bool {
		return strings.Contains(log.String(), "the broker did not take every message")
	})
	if left := b.unpublished(); len(left) != 1 {
		t.Fatalf("rows %v are unpublished while the queue is full, want one", left)
	}

	// With room again, the same row goes.
	queue, err := b.ch.Consume("tiny", "", true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for range queue {
		}
	}()
	eventually(t, 10*time.Second, "the row is published after the queue had room", func() bool { return len(b.unpublished()) == 0 })
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
}

// One queue that is full must not hold up the messages for the others. The
// rows it refuses are the oldest, and a relay that took the oldest rows again
// in every round would never get to what lies behind them.
func TestAFullQueueDoesNotHoldUpTheOthers(t *testing.T) {
	b := start(t, 1, relay.ConfirmWait)
	sms, _ := b.approve()
	b.once(b.relay)
	b.once(b.relay)
	b.once(b.relay) // through the outbox, so that the next round starts at the oldest row
	if left := b.unpublished(); len(left) != 0 {
		t.Fatalf("rows %v are left of the first approval", left)
	}
	b.fill(b.relay, b.tiny(sms))
	refused := b.unpublished()

	next, _ := b.approve()
	queue := b.consume(broker.SendQueue(broker.SMS))
	b.next(queue, promptly) // of the first approval
	for round := 0; round < 4; round++ {
		b.once(b.relay)
	}
	if left := b.unpublished(); len(left) != 1 || left[0] != refused[0] {
		t.Fatalf("rows %v are unpublished after four rounds, want only the refused row %v", left, refused)
	}
	if _, m := b.next(queue, promptly); m.DeliveryID != next {
		t.Errorf("the message behind the refused row asks for %+v", m)
	}

	// The row that was passed over is not forgotten: when the relay has been
	// through the outbox it starts at the oldest row again, and with room in
	// its queue the row goes.
	room, err := b.ch.Consume("tiny", "", true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for range room {
		}
	}()
	eventually(t, 10*time.Second, "the row that was passed over is published", func() bool {
		b.once(b.relay)
		return len(b.unpublished()) == 0
	})
}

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

// Several messages without a queue in one round: each of them comes back, and
// none of them is marked. The relay has room for as many returns as a round
// has messages; with less the client would drop a return after five seconds,
// and the row would be marked although no queue took its message.
func TestSeveralMessagesWithoutAQueueInOneRound(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.once(b.relay)
	for range 3 {
		b.exec("insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, $2, 'send.fax', '{}')", sms, broker.Exchange)
	}
	lost := b.unpublished()
	b.approve()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	round, err := b.relay.Once(ctx, b.db)
	if !errors.Is(err, relay.ErrUnroutable) {
		t.Fatalf("the error is %v", err)
	}
	for _, id := range lost {
		if !strings.Contains(err.Error(), "row "+strconv.FormatInt(id, 10)+" ") {
			t.Errorf("the error does not name row %d: %v", id, err)
		}
	}
	if round != (relay.Round{Taken: 5, Published: 2}) {
		t.Errorf("the round: %+v, want five rows taken and the two with a queue published", round)
	}
	if left := b.unpublished(); len(left) != 3 {
		t.Errorf("rows %v are unpublished, want the three without a queue, %v", left, lost)
	}
}

// stopAtMark is a database whose caller gives up at the moment a round wants
// to mark its rows.
type stopAtMark struct {
	relay.DB
	stop func()
}

func (s stopAtMark) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := s.DB.Begin(ctx)
	return stopTx{tx, s.stop}, err
}

type stopTx struct {
	pgx.Tx
	stop func()
}

func (s stopTx) Exec(ctx context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	s.stop()
	return pgconn.CommandTag{}, ctx.Err()
}

// A round that is stopped in its middle still undoes its transaction. With a
// context that is over, pgx would not roll back, it would close the
// connection.
func TestAStoppedRoundKeepsTheConnection(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	b.approve()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if _, err := b.relay.Once(ctx, stopAtMark{b.db, stop}); !errors.Is(err, context.Canceled) {
		t.Fatalf("the round ended with %v, want the stop", err)
	}
	if err := b.db.Ping(context.Background()); err != nil {
		t.Errorf("the round lost the connection to the database: %v", err)
	}
	if left := b.unpublished(); len(left) != 2 {
		t.Errorf("rows %v are unpublished after a round that was stopped before its mark, want both", left)
	}
}

// flaky is a database whose first transactions cannot be opened.
type flaky struct {
	relay.DB
	failures atomic.Int32
}

func (f *flaky) Begin(ctx context.Context) (pgx.Tx, error) {
	if f.failures.Add(-1) >= 0 {
		return nil, errors.New("the database does not answer")
	}
	return f.DB.Begin(ctx)
}

// The relay publishes what is written while it runs, goes on after the
// database failed and says so in its log, and ends without an error when it
// is told to stop.
func TestTheRelayRunsUntilItIsStopped(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	db := &flaky{DB: testdb.Connect(t, b.url)}
	db.failures.Store(1)
	var log recorder
	done := b.runOn(ctx, b.relay, db, short, log.logger())

	sms, _ := b.approve()
	queue := b.consume(broker.SendQueue(broker.SMS))
	if _, m := b.next(queue, 5*time.Second); m.DeliveryID != sms {
		t.Errorf("the message asks for %+v", m)
	}
	if said := log.String(); strings.Count(said, "the relay will try again") != 1 || !strings.Contains(said, "the database does not answer") {
		t.Errorf("the log after one failure of the database: %q", said)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v, want no error after a stop", err)
	}
}

// A round publishes its rows and then cannot mark them. The next round
// publishes them again and marks them. The relay says that it tried again;
// it does not say that the broker refused something, because it did not.
func TestARoundThatFailedIsNotCountedAsRefused(t *testing.T) {
	b := start(t, 2, relay.ConfirmWait)
	b.approve() // two rows: a whole batch
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var log recorder
	done := b.runOn(ctx, b.relay, failingMark{testdb.Connect(t, b.url), &atomic.Bool{}}, short, log.logger())
	eventually(t, 10*time.Second, "both rows are marked", func() bool { return len(b.unpublished()) == 0 })
	time.Sleep(300 * time.Millisecond) // some rounds more, with nothing to do
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
	said := log.String()
	if strings.Count(said, "the relay will try again") != 1 {
		t.Errorf("the log does not have the one round that failed: %q", said)
	}
	if strings.Contains(said, "the broker did not take every message") {
		t.Errorf("the relay says that the broker refused something, and it took everything: %q", said)
	}
}

// timed is a database that notes when each round begins, and whose first
// rounds do what a test says: fail at once, or hang until the round gives up.
type timed struct {
	relay.DB
	mu     sync.Mutex
	began  []time.Time
	fail   int       // so many of the first rounds fail
	hang   int       // so many of the first rounds hang
	gaveUp time.Time // when the last round that hung was given up
}

func (d *timed) Begin(ctx context.Context) (pgx.Tx, error) {
	d.mu.Lock()
	d.began = append(d.began, time.Now())
	n := len(d.began)
	d.mu.Unlock()
	switch {
	case n <= d.hang:
		<-ctx.Done()
		d.mu.Lock()
		d.gaveUp = time.Now()
		d.mu.Unlock()
		return nil, ctx.Err()
	case n <= d.fail:
		return nil, errors.New("the database does not answer")
	}
	return d.DB.Begin(ctx)
}

func (d *timed) rounds() []time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]time.Time(nil), d.began...)
}

// After a round that failed the relay waits a second before the next one,
// whatever its idle time is: a database in trouble is not asked five times
// a second, and the log does not fill with the same line.
func TestAFailedRoundIsFollowedByAPause(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	b.approve()
	db := &timed{DB: testdb.Connect(t, b.url), fail: 2}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := b.runOn(ctx, b.relay, db, short, quiet)
	eventually(t, 10*time.Second, "the rows are published after two rounds that failed", func() bool { return len(b.unpublished()) == 0 })
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
	began := db.rounds()
	for i := 1; i <= 2; i++ {
		if gap := began[i].Sub(began[i-1]); gap < time.Second || gap > 3*time.Second {
			t.Errorf("round %d began %v after the failed round before it, want a second", i+1, gap)
		}
	}
}

// After it has been through an outbox in which the broker refused a row, the
// relay waits a second too, before it offers the row again.
func TestARefusedRowIsOfferedAgainAfterAPause(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.once(b.relay)
	b.fill(b.relay, b.tiny(sms))
	db := &timed{DB: testdb.Connect(t, b.url)}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := b.runOn(ctx, b.relay, db, short, quiet)
	time.Sleep(2500 * time.Millisecond)
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
	// At the start, a second later and two seconds later; with the idle time
	// of 20 ms between them there would be a hundred.
	if n := len(db.rounds()); n < 2 || n > 4 {
		t.Errorf("the relay offered a refused row %d times in two and a half seconds, want three", n)
	}
}

// A database that keeps its connection and does not answer: the round is
// given up after three times the wait for its confirmations, the relay says
// so, and the next round goes through.
func TestARoundHasATimeLimit(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	r := b.newRelay(relay.Batch, 200*time.Millisecond)
	db := &timed{DB: testdb.Connect(t, b.url), hang: 1}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var log recorder
	// The first round begins at once. Its clock runs before it asks the
	// database, so from there on it would look a little shorter than it is.
	begun := time.Now()
	done := b.runOn(ctx, r, db, short, log.logger())
	if _, m := b.next(b.consume(broker.SendQueue(broker.SMS)), 10*time.Second); m.DeliveryID != sms {
		t.Errorf("the message asks for %+v", m)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
	db.mu.Lock()
	waited := db.gaveUp.Sub(begun)
	db.mu.Unlock()
	if waited < 600*time.Millisecond || waited > 3*time.Second {
		t.Errorf("the round that hung was given up after %v, want three times its wait of 200 ms", waited)
	}
	if said := log.String(); strings.Count(said, "the relay will try again") != 1 {
		t.Errorf("the log does not have the one round that was given up: %q", said)
	}
}

// The database ends the relay's connections, as a restart of PostgreSQL does.
// The relay goes on with new ones.
func TestTheRelayGoesOnAfterItLostItsConnections(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := b.run(ctx, b.relay, short, quiet)
	time.Sleep(100 * time.Millisecond) // some rounds, so that the pool has a connection to lose
	b.exec("select pg_terminate_backend(pid) from pg_stat_activity where datname = current_database() and pid <> pg_backend_pid()")
	sms, _ := b.approve()
	if _, m := b.next(b.consume(broker.SendQueue(broker.SMS)), 5*time.Second); m.DeliveryID != sms {
		t.Errorf("the message asks for %+v", m)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
}

// After a round that took a whole batch, the next one follows at once: with a
// pause after every round a backlog would go out one batch at a time.
func TestAFullRoundIsFollowedAtOnce(t *testing.T) {
	b := start(t, 1, relay.ConfirmWait)
	_, email := b.approve() // two rows, the e-mail second
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := b.run(ctx, b.relay, time.Minute, quiet)
	if _, m := b.next(b.consume(broker.SendQueue(broker.Email)), 5*time.Second); m.DeliveryID != email {
		t.Errorf("the message asks for %+v", m)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
}

// Without its connection the relay cannot publish, and it must not look
// alive: it ends with an error, also when the outbox is empty.
func TestTheRelayEndsWhenItsConnectionIsClosed(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	conn := testbroker.Dial(t, b.vhost)
	r, err := relay.New(conn, relay.Batch, relay.ConfirmWait)
	if err != nil {
		t.Fatal(err)
	}
	done := b.run(context.Background(), r, short, quiet)
	time.Sleep(100 * time.Millisecond) // some rounds with nothing to do
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ended(t, done, 5*time.Second); err == nil || !strings.Contains(err.Error(), "the AMQP channel of the relay is closed") {
		t.Errorf("the relay ended with %v, want the error of a closed channel", err)
	}
}

// A row that names an exchange that does not exist is not returned: the
// broker closes the channel for it. The relay ends, and its error has the
// broker's reason.
func TestAnExchangeThatDoesNotExistEndsTheRelay(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.once(b.relay)
	b.exec("insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, 'nowhere', 'send.sms', '{}')", sms)
	done := b.run(context.Background(), b.relay, short, quiet)
	err := ended(t, done, 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "nowhere") || !strings.Contains(err.Error(), "404") {
		t.Errorf("the relay ended with %v, want the broker's 404 for the exchange", err)
	}
	if left := b.unpublished(); len(left) != 1 {
		t.Errorf("rows %v are unpublished, want the one for the missing exchange", left)
	}
}

// A message without a queue ends the relay: the topology is broken, and the
// process that runs it has to stop and say so.
func TestTheRelayEndsWhenAMessageComesBack(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.exec("insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, $2, 'send.fax', '{}')", sms, broker.Exchange)
	done := b.run(context.Background(), b.relay, short, quiet)
	if err := ended(t, done, 5*time.Second); !errors.Is(err, relay.ErrUnroutable) {
		t.Errorf("the relay ended with %v, want the error of a message without a queue", err)
	}
}

func TestARelayNeedsABatchAndAWait(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	for _, c := range []struct {
		batch int
		wait  time.Duration
	}{{0, time.Second}, {-1, time.Second}, {10, 0}, {10, -time.Second}} {
		if _, err := relay.New(b.conn, c.batch, c.wait); err == nil {
			t.Errorf("a relay with a batch of %d and a wait of %v was made", c.batch, c.wait)
		}
	}
}
