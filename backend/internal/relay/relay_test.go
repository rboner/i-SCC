package relay_test

// These tests run against a real RabbitMQ and a real PostgreSQL, the ones
// `make test` starts. Each test has a virtual host and a database of its own.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// An undelayed message takes a few milliseconds from publish to receipt. A
// second leaves room for a busy machine.
const promptly = time.Second

const (
	phone = "905321110001"
	mail  = "one@example.com"
)

// bench is a migrated database with one customer who can be reached on both
// channels, and a virtual host with the queues of the project.
type bench struct {
	t     *testing.T
	db    *pgx.Conn
	url   string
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

	b.conn = testbroker.Dial(t, testbroker.New(t))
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

// newRelay returns a relay on a channel of its own.
func (b *bench) newRelay(batch int, wait time.Duration) *relay.Relay {
	b.t.Helper()
	r, err := relay.New(b.channel(), batch, wait)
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
	if arrived := time.Now(); arrived.Before(due) {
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
	if round := b.once(b.relay); round != (relay.Round{Taken: 3, Published: 3}) {
		t.Fatalf("the first round: %+v, want a batch of three", round)
	}
	if left := b.unpublished(); len(left) != 1 || left[0] != rows[3] {
		t.Errorf("rows %v are left, want the newest, %d", left, rows[3])
	}
	if round := b.once(b.relay); round != (relay.Round{Taken: 1, Published: 1}) {
		t.Errorf("the second round: %+v", round)
	}
}

// Without a confirmation in time the row stays, and a later round publishes
// it again. The message is then in the queue twice, which is what the rule
// about stale messages is for.
func TestWithoutAConfirmationInTimeTheRowStays(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	impatient := b.newRelay(relay.Batch, time.Nanosecond)
	if round := b.once(impatient); round != (relay.Round{Taken: 2, Published: 0}) {
		t.Fatalf("a round that does not wait for the broker: %+v, want two rows taken and none marked", round)
	}
	if left := b.unpublished(); len(left) != 2 {
		t.Fatalf("%d rows are unpublished, want both", len(left))
	}
	if round := b.once(b.relay); round != (relay.Round{Taken: 2, Published: 2}) {
		t.Fatalf("the later round: %+v", round)
	}
	queue := b.consume(broker.SendQueue(broker.SMS))
	for copy := 1; copy <= 2; copy++ {
		if _, m := b.next(queue, promptly); m.DeliveryID != sms || m.AttemptNo != 1 {
			t.Errorf("copy %d asks for %+v", copy, m)
		}
	}
}

// A queue that is full refuses the message, and the row stays for a later
// round. That is not an error: the row is published when there is room.
//
// The broker does not hold the length of a quorum queue exactly: what is
// published in one go when the queue has room is taken, also beyond the
// limit. So the test fills the queue with one round and looks at the next.
func TestAFullQueueKeepsTheRow(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.once(b.relay)
	tiny := amqp.Table{"x-queue-type": "quorum", "x-max-length": int32(1), "x-overflow": "reject-publish"}
	if _, err := b.ch.QueueDeclare("tiny", true, false, false, false, tiny); err != nil {
		t.Fatal(err)
	}
	if err := b.ch.QueueBind("tiny", "tiny", broker.Exchange, false, nil); err != nil {
		t.Fatal(err)
	}
	add := func() {
		b.exec("insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, $2, 'tiny', '{}')", sms, broker.Exchange)
	}
	add()
	if round := b.once(b.relay); round != (relay.Round{Taken: 1, Published: 1}) {
		t.Fatalf("the round that fills the queue: %+v", round)
	}
	// The broker tells the publishing side that the queue is full a moment
	// after it is, so a round or two more may still be taken.
	refused := false
	for try := 0; try < 20 && !refused; try++ {
		add()
		round := b.once(b.relay)
		refused = round == relay.Round{Taken: 1, Published: 0}
	}
	if !refused {
		t.Fatal("the full queue never refused a message")
	}
	kept := b.unpublished()
	if len(kept) != 1 {
		t.Fatalf("rows %v are unpublished, want the one the queue refused", kept)
	}

	// With room again, the same row goes.
	queue, err := b.ch.Consume("tiny", "", true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	published := false
	for deadline := time.Now().Add(10 * time.Second); !published && time.Now().Before(deadline); {
		select {
		case <-queue:
		case <-time.After(100 * time.Millisecond):
		}
		published = b.once(b.relay) == relay.Round{Taken: 1, Published: 1}
	}
	if !published || len(b.unpublished()) != 0 {
		t.Errorf("the row was not published after the queue had room: rows %v are left", b.unpublished())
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

var quiet = slog.New(slog.DiscardHandler)

// run starts Run and returns what it ends with. The relay gets a connection
// to the database of its own when it is given none: a connection does one
// thing at a time, and the test goes on using its own.
func (b *bench) run(ctx context.Context, r *relay.Relay, db relay.DB) <-chan error {
	b.t.Helper()
	if db == nil {
		db = testdb.Connect(b.t, b.url)
	}
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx, db, 20*time.Millisecond, quiet) }()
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

// The relay publishes what is written while it runs, goes on after the
// database failed, and ends without an error when it is told to stop.
func TestTheRelayRunsUntilItIsStopped(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	db := &flaky{DB: testdb.Connect(t, b.url)}
	db.failures.Store(1)
	done := b.run(ctx, b.relay, db)

	sms, _ := b.approve()
	queue := b.consume(broker.SendQueue(broker.SMS))
	if _, m := b.next(queue, 5*time.Second); m.DeliveryID != sms {
		t.Errorf("the message asks for %+v", m)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v, want no error after a stop", err)
	}
}

// Without its channel the relay cannot publish, and it must not look alive:
// it ends with an error, also when the outbox is empty.
func TestTheRelayEndsWhenItsChannelIsClosed(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	ch := b.channel()
	r, err := relay.New(ch, relay.Batch, relay.ConfirmWait)
	if err != nil {
		t.Fatal(err)
	}
	done := b.run(context.Background(), r, nil)
	time.Sleep(100 * time.Millisecond) // some rounds with nothing to do
	if err := ch.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ended(t, done, 5*time.Second); err == nil {
		t.Error("the relay ended without an error although its channel was closed")
	}
}

// A message without a queue ends the relay: the topology is broken, and the
// process that runs it has to stop and say so.
func TestTheRelayEndsWhenAMessageComesBack(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.exec("insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, $2, 'send.fax', '{}')", sms, broker.Exchange)
	done := b.run(context.Background(), b.relay, nil)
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
		if _, err := relay.New(b.channel(), c.batch, c.wait); err == nil {
			t.Errorf("a relay with a batch of %d and a wait of %v was made", c.batch, c.wait)
		}
	}
}
