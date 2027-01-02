package worker

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/sender"
)

// The six steps for a message of each channel: the call carries the id of the
// delivery and what the row holds, the row is sent, and the message is
// acknowledged, which shows in a queue that stays empty when the worker is
// gone.
func TestAMessageGoesThroughTheSixSteps(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	b.flush()
	w := b.run(quick(), nil)
	for id, want := range map[string]sender.Message{
		sms:   {Channel: broker.SMS, Address: phone, Text: "hello"},
		email: {Channel: broker.Email, Address: mail, Subject: "Offer", Text: "hello"},
	} {
		if r := b.until(id, delivery.Sent); r.attempts != 1 || r.attemptNo != 1 || r.maybe || r.lastError != "" {
			t.Errorf("%s: the row is %+v", want.Channel, r)
		}
		calls := b.provider.got(id)
		if len(calls) != 1 || calls[0].m != want {
			t.Errorf("%s: the calls are %+v, want one with %+v", want.Channel, calls, want)
		}
	}
	if err := w.stop(); err != nil {
		t.Errorf("the worker ended with %v", err)
	}
	for _, queue := range []string{broker.SendQueue(broker.SMS), broker.SendQueue(broker.Email)} {
		if !b.empty(queue) {
			t.Errorf("a message is back in %s: a message that was handled was not acknowledged", queue)
		}
	}
	if said := b.log.String(); said != "" {
		t.Errorf("a run without a fault logged %q", said)
	}
}

// A message is acknowledged after its result is written, not before. A worker
// that dies in the middle of a call leaves the message to the broker, which
// gives it to the next worker; there the row decides.
func TestAMessageIsNotAcknowledgedBeforeItsResult(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("update channel_consents set allowed = false where channel = 'email'")
	release := make(chan struct{})
	defer close(release)
	b.provider.hold = release
	b.flush()
	w := b.run(quick(), nil)
	select {
	case <-b.provider.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the provider was not called")
	}
	queue := broker.SendQueue(broker.SMS)
	if n := b.ready(queue); n != 0 {
		t.Fatalf("%d messages are in the queue while the call is on its way", n)
	}
	// The worker is gone, all at once.
	if err := w.conn.Close(); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "the message of the call that was on its way is back in its queue", func() bool { return b.ready(queue) == 1 })
	if r := b.row(sms); r.state != delivery.Sending {
		t.Errorf("the row is %s, want still claimed", r.state)
	}
}

// A stale message is dropped, and it takes no turn at the rate limit: with
// one call every five seconds, the message behind four stale ones would
// otherwise wait twenty. A message whose row does not exist is stale too,
// and gets a line in the log.
func TestAStaleMessageTakesNoTurn(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	queue := broker.SendQueue(broker.SMS)
	b.publish(queue, delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 2})
	b.publish(queue, delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 7})
	b.publish(queue, delivery.Message{DeliveryID: "00000000-0000-4000-8000-000000000000", Channel: broker.SMS, AttemptNo: 1})
	b.publish(queue, "{}")
	b.flush() // the message of the approval comes last

	cfg := quick()
	cfg.SendRate, cfg.SendHandlers = 0.2, 1
	w := b.run(cfg, nil)
	eventually(t, 4*time.Second, "the message behind the stale ones is sent", func() bool { return b.row(sms).state == delivery.Sent })
	if calls := b.provider.got(sms); len(calls) != 1 || b.provider.count() > 2 { // the SMS, and the e-mail of the approval
		t.Errorf("the provider got %d calls for the SMS and %d in all, want one for each row", len(calls), b.provider.count())
	}
	if said := b.log.String(); strings.Count(said, "a message for a delivery that does not exist is dropped") != 2 {
		t.Errorf("the log has not one line for each of the two messages without a row: %q", said)
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if !b.empty(queue) {
		t.Errorf("a message is back in %s: a stale message was not acknowledged", queue)
	}
}

// A message that no worker can read is rejected, and the broker puts it into
// the dead letter queue of its channel. The messages behind it are handled.
func TestAMessageThatCannotBeReadGoesToTheDeadLetterQueue(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	for _, body := range []string{"not a message", `{"delivery_id": 5}`} {
		b.publish(broker.SendQueue(broker.SMS), body)
	}
	b.flush()
	b.run(quick(), nil)
	b.until(sms, delivery.Sent)

	dead, err := b.ch.Consume(broker.DeadLetterQueue(broker.SMS), "", true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for range 2 {
		select {
		case d := <-dead:
			got[string(d.Body)] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("the dead letter queue has %v, want both messages that cannot be read", got)
		}
	}
	if !got["not a message"] || !got[`{"delivery_id": 5}`] {
		t.Errorf("the dead letter queue has %v", got)
	}
	if said := b.log.String(); strings.Count(said, "a message that cannot be read goes to the dead letter queue") != 2 {
		t.Errorf("the log: %q", said)
	}
}

// Consent is read at the claim: a row whose consent is gone is skipped
// without a call, and its message is done with.
func TestARowWhoseConsentIsGoneGetsNoCall(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	b.exec("update channel_consents set allowed = false where channel = 'sms'")
	b.flush()
	w := b.run(quick(), nil)
	if r := b.until(sms, delivery.Skipped); r.attempts != 0 || r.lastError != delivery.NoConsent {
		t.Errorf("the row is %+v", r)
	}
	b.until(email, delivery.Sent)
	if calls := b.provider.got(sms); len(calls) != 0 {
		t.Errorf("the provider was called for an address without consent: %+v", calls)
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message is back in its queue: it was not acknowledged")
	}
}

// While a channel is paused its messages wait, unacknowledged, and the call
// is made when the pause is over. The other channel goes on.
func TestAPausedChannelIsWaitedFor(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	paused := time.Now().Add(800 * time.Millisecond)
	if err := delivery.PauseChannel(context.Background(), b.db, broker.SMS, paused); err != nil {
		t.Fatal(err)
	}
	b.flush()
	db := &shaky{DB: b.db}
	b.run(quick(), db)
	b.until(email, delivery.Sent)
	if at := b.provider.got(email)[0].at; !at.Before(paused) {
		t.Errorf("the e-mail waited for the pause of the SMS channel: it was called %v after its end", at.Sub(paused))
	}
	if r := b.row(sms); r.state != delivery.Queued {
		t.Errorf("the SMS is %s while its channel is paused, want queued", r.state)
	}
	b.until(sms, delivery.Sent)
	if at := b.provider.got(sms)[0].at; at.Before(paused) {
		t.Errorf("the SMS was called %v before the pause was over", paused.Sub(at))
	}
	// It waited, it did not ask the database again and again: one look for
	// each message, and one more for the SMS after the pause.
	if n := db.looks.Load(); n != 3 {
		t.Errorf("the worker looked at the rows %d times, want 3", n)
	}
}

// The clock is set back while the worker waits, as the one of a virtual
// machine is now and then, by less than a millisecond. The pause is over when
// the clock says so, and the row is not asked for before that.
func TestAClockThatIsSetBackDuringAPause(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	const back = 300 * time.Millisecond
	paused := time.Now().Add(800 * time.Millisecond)
	if err := delivery.PauseChannel(context.Background(), b.db, broker.SMS, paused); err != nil {
		t.Fatal(err)
	}
	b.flush()
	db := &shaky{DB: b.db}
	b.run(quick(), db)
	b.until(email, delivery.Sent)
	// The clock is set back when the SMS waits already: the claim and the
	// result of the e-mail have begun a transaction each, and the claim of the
	// SMS has begun the third.
	eventually(t, 5*time.Second, "the SMS is being claimed", func() bool { return db.begins.Load() >= 3 })
	time.Sleep(50 * time.Millisecond)
	if !time.Now().Before(paused) {
		t.Fatal("the pause is over already, so the test shows nothing")
	}
	b.ahead.Store(int64(-back))
	b.until(sms, delivery.Sent)
	if at := b.provider.got(sms)[0].at; at.Before(paused.Add(back)) {
		t.Errorf("the SMS was called %v before the clock of the worker came to the end of the pause", paused.Add(back).Sub(at))
	}
	if n := db.looks.Load(); n != 3 {
		t.Errorf("the worker looked at the rows %d times, want 3", n)
	}
}

// A message that comes before its row is due waits for the rest of the time,
// and is counted: the broker is meant to hold it.
func TestAMessageThatComesEarlyWaits(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.provider.answer(sms, delivery.Result{Kind: delivery.Retryable, Error: "503 outage"})
	b.flush()
	cfg := quick()
	cfg.Backoff.Unit = 500 * time.Millisecond // the repeat is due half a second after the call
	w := b.run(cfg, nil)
	waiting := b.until(sms, delivery.RetryWait)
	// The repeat, without the delivery time that the relay would give it.
	b.publish(broker.RetryQueue(broker.SMS), delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 2})
	if r := b.until(sms, delivery.Sent); r.attempts != 2 {
		t.Errorf("the row is %+v", r)
	}
	calls := b.provider.got(sms)
	if len(calls) != 2 || calls[1].at.Before(waiting.due) {
		t.Errorf("the repeat was called %v before the row was due", waiting.due.Sub(calls[len(calls)-1].at))
	}
	if n := w.w.Early(); n != 1 {
		t.Errorf("%d messages were counted as early, want 1", n)
	}
}

// beforeClaim is a database in which something happens right before the first
// transaction that a worker opens, which is its claim.
type beforeClaim struct {
	DB
	once sync.Once
	do   func()
}

func (b *beforeClaim) Begin(ctx context.Context) (pgx.Tx, error) {
	b.once.Do(b.do)
	return b.DB.Begin(ctx)
}

// The row is taken between the look at it and the claim, as when a message is
// in the queue twice and another handler has the other one. The claim finds
// it stale: no call, and the message is acknowledged.
func TestAMessageThatIsStaleAtItsClaim(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	b.exec("update outbox set published_at = now() where delivery_id = $1", email)
	b.flush()
	taken := make(chan struct{})
	db := &beforeClaim{DB: b.db, do: func() {
		defer close(taken)
		if c, err := delivery.ClaimDelivery(context.Background(), b.db, delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 1}, time.Now()); err != nil || c.Outcome != delivery.Claimed {
			t.Errorf("the other claim: %s, %v", c.Outcome, err)
		}
	}}
	w := b.run(quick(), db)
	select {
	case <-taken:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not try to claim the row")
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if n := b.provider.count(); n != 0 {
		t.Errorf("the provider got %d calls for a row that somebody else has", n)
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message is back in its queue: it was not acknowledged")
	}
}

// bothLooked is a database in which nobody goes on from the first look before
// a second one has read the row too.
type bothLooked struct {
	DB
	looks atomic.Int32
	alone atomic.Bool // a look that waited for the second one in vain
	both  chan struct{}
}

func (d *bothLooked) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return heldRow{d.DB.QueryRow(ctx, sql, args...), d}
}

type heldRow struct {
	pgx.Row
	db *bothLooked
}

func (r heldRow) Scan(dest ...any) error {
	err := r.Row.Scan(dest...)
	if r.db.looks.Add(1) == 2 {
		close(r.db.both)
	}
	select {
	case <-r.db.both:
	case <-time.After(5 * time.Second):
		r.db.alone.Store(true)
	}
	return err
}

// The same message is in the queue twice, and two handlers look at the row before
// either claims it. One claims and calls. The other learns at its claim that
// the row is taken, and its message goes too: left alone it would keep a place
// of the consumer until the channel closes.
func TestTheSameMessageTwiceAtTheSameMoment(t *testing.T) {
	b := start(t)
	id := b.direct(broker.SendQueue(broker.SMS), 1)[0]
	b.publish(broker.SendQueue(broker.SMS), delivery.Message{DeliveryID: id, Channel: broker.SMS, AttemptNo: 1})
	db := &bothLooked{DB: b.db, both: make(chan struct{})}
	w := b.run(quick(), db)
	b.until(id, delivery.Sent)
	if err := w.stop(); err != nil {
		t.Errorf("the worker ended with %v", err)
	}
	if db.alone.Load() {
		t.Error("the two handlers did not look at the row at the same time, so the test shows nothing")
	}
	if n := len(b.provider.got(id)); n != 1 || db.looks.Load() < 2 {
		t.Errorf("%d calls after %d looks, want one call after two", n, db.looks.Load())
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the second message is still in the queue")
	}
}
