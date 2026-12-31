package relay_test

import (
	"context"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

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

// A refused row can fill a round, and the round that ends the way through the
// outbox is then an empty one. The relay still knows of the row: it says so and
// waits a second. Once the row is published, it says nothing more.
func TestARefusedRowInAFullRound(t *testing.T) {
	b := start(t, 1, relay.ConfirmWait)
	sms, _ := b.approve()
	for range 3 {
		b.once(b.relay) // through the outbox
	}
	b.fill(b.relay, b.tiny(sms))
	db := &timed{DB: testdb.Connect(t, b.url)}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var log recorder
	done := b.runOn(ctx, b.relay, db, short, log.logger())
	warnings := func() int { return strings.Count(log.String(), "the broker did not take every message") }
	time.Sleep(2500 * time.Millisecond)
	// One empty round at first, and then two on each of three ways through
	// the outbox, a second apart. With the idle time of 20 ms between them
	// there would be two hundred.
	if n := len(db.rounds()); n < 3 || n > 8 {
		t.Errorf("%d rounds in two and a half seconds, want seven", n)
	}
	if n := warnings(); n < 1 || n > 3 {
		t.Errorf("the relay said %d times that a row stays, want three", n)
	}

	room, err := b.ch.Consume("tiny", "", true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for range room {
		}
	}()
	eventually(t, 10*time.Second, "the row is published after the queue had room", func() bool { return len(b.unpublished()) == 0 })
	before := warnings()
	time.Sleep(1500 * time.Millisecond)
	if n := warnings(); n != before {
		t.Errorf("the relay said %d times more that a row stays, and none does", n-before)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
}
