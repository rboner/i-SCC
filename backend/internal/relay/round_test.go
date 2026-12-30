package relay_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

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
