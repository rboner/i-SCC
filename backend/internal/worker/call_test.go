package worker

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/sender"
)

// What the retry rule makes of each result of a call. The worker passes the
// result on and writes nothing of its own, but for a 429: that pauses the
// channel for as long as the provider asked.
func TestWhatBecomesOfTheResultOfACall(t *testing.T) {
	b := start(t)
	permanent, _ := b.approve()
	unknown, _ := b.approve()
	retryable, limited := b.approve()
	b.provider.answer(permanent, delivery.Result{Kind: delivery.Permanent, Error: "400 permanent_error"})
	b.provider.answer(unknown, delivery.Result{Kind: delivery.Unknown, Error: "no answer from the provider: EOF"})
	b.provider.answer(retryable, delivery.Result{Kind: delivery.Retryable, Error: "503 outage"})
	b.provider.answer(limited, delivery.Result{Kind: delivery.RateLimited, Error: "429 throttled", RetryAfter: 30 * time.Second})
	b.flush()
	cfg := quick()
	cfg.Backoff.Unit = time.Hour // no repeat while the test looks
	before := time.Now()
	b.run(cfg, nil)

	if r := b.until(permanent, delivery.Failed); r.attempts != 1 || r.maybe || r.lastError != "400 permanent_error" {
		t.Errorf("after a permanent error: %+v", r)
	}
	if r := b.until(unknown, delivery.RetryWait); r.attempts != 1 || r.attemptNo != 2 || !r.maybe {
		t.Errorf("after a call without an answer: %+v, want a repeat and the mark that it may have arrived", r)
	}
	if r := b.until(retryable, delivery.RetryWait); r.attempts != 1 || r.attemptNo != 2 || r.maybe || r.lastError != "503 outage" {
		t.Errorf("after a 503: %+v", r)
	}
	if r := b.until(limited, delivery.RetryWait); r.attempts != 1 || r.attemptNo != 2 || r.maybe {
		t.Errorf("after a 429: %+v", r)
	}
	after := time.Now()
	var smsPause, mailPause *time.Time
	if err := b.db.QueryRow(context.Background(),
		"select (select paused_until from channel_state where channel = 'sms'), (select paused_until from channel_state where channel = 'email')").
		Scan(&smsPause, &mailPause); err != nil {
		t.Fatal(err)
	}
	if smsPause != nil {
		t.Errorf("the SMS channel is paused until %v, although no SMS got a 429", smsPause)
	}
	if mailPause == nil || mailPause.Before(before.Add(30*time.Second)) || mailPause.After(after.Add(30*time.Second)) {
		t.Errorf("the e-mail channel is paused until %v, want 30 seconds after the 429, which came between %v and %v", mailPause, before, after)
	}
}

// A call that fails comes back through the outbox and the retry queue, with
// the same key, until the provider takes the message.
func TestARepeatComesBackThroughTheRetryQueue(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.provider.answer(sms,
		delivery.Result{Kind: delivery.Retryable, Error: "503 outage"},
		delivery.Result{Kind: delivery.Unknown, Error: "no answer from the provider: EOF"})
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	relayed := make(chan error, 1)
	go func() { relayed <- b.relay.Run(ctx, b.db, 10*time.Millisecond, slog.New(slog.DiscardHandler)) }()
	b.run(quick(), nil)

	if r := b.until(sms, delivery.Sent); r.attempts != 3 || r.attemptNo != 3 || !r.maybe {
		t.Errorf("the row is %+v, want sent at the third call, with the mark of the call without an answer", r)
	}
	if calls := b.provider.got(sms); len(calls) != 3 {
		t.Errorf("the provider got %d calls for the delivery, want 3", len(calls))
	}
	var repeats int
	if err := b.db.QueryRow(ctx, "select count(*) from outbox where delivery_id = $1 and routing_key = $2 and published_at is not null", sms, broker.RetryQueue(broker.SMS)).Scan(&repeats); err != nil {
		t.Fatal(err)
	}
	if repeats != 2 {
		t.Errorf("%d repeats went through the retry queue, want 2", repeats)
	}
	stop()
	if err := <-relayed; err != nil {
		t.Errorf("the relay ended with %v", err)
	}
}

// With too little of the lease left no call is made. The row stays claimed
// for the sweeper, and the message is done with.
func TestTooLittleOfTheLeaseForACall(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.flush()
	cfg := quick()
	cfg.MinLease = delivery.Lease + time.Second
	w := b.run(cfg, nil)
	eventually(t, 5*time.Second, "the worker says that it made no call", func() bool {
		return strings.Count(b.log.String(), "too little of the lease is left for a call") == 2
	})
	if r := b.row(sms); r.state != delivery.Sending || r.attempts != 0 {
		t.Errorf("the row is %+v, want claimed and without a counted call", r)
	}
	if n := b.provider.count(); n != 0 {
		t.Errorf("the provider got %d calls", n)
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message is back in its queue: it was not acknowledged")
	}
}

// The provider answers a 429 after the lease is gone and the sweeper has
// ended the attempt. The result is not written, the row stays what the
// sweeper made of it, and the channel is paused all the same.
func TestA429ThatComesAfterTheLeaseWasLost(t *testing.T) {
	b := start(t)
	ctx := context.Background()
	sms, _ := b.approve()
	b.exec("update channel_consents set allowed = false where channel = 'email'")
	b.provider.answer(sms, delivery.Result{Kind: delivery.RateLimited, Error: "429 throttled", RetryAfter: 30 * time.Second})
	release := make(chan struct{})
	b.provider.hold = release
	b.flush()
	cfg := quick()
	cfg.Backoff.Unit = time.Hour
	b.run(cfg, nil)
	select {
	case <-b.provider.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the provider was not called")
	}
	// The sweeper of another worker, a moment after the lease ran out.
	late := time.Now().Add(delivery.Lease + time.Second)
	if n, err := delivery.SweepLeases(ctx, b.db, late, cfg.Backoff); err != nil || n != 1 {
		t.Fatalf("the sweep ended %d attempts, %v", n, err)
	}
	swept := b.row(sms)
	before := time.Now()
	close(release)
	eventually(t, 5*time.Second, "the worker says that the lease was lost", func() bool {
		return strings.Contains(b.log.String(), "the lease was lost before the result was written")
	})
	if r := b.row(sms); r != swept || r.state != delivery.RetryWait || r.attempts != 1 || !r.maybe {
		t.Errorf("the row is %+v, want what the sweeper wrote, %+v", r, swept)
	}
	var paused *time.Time
	if err := b.db.QueryRow(ctx, "select paused_until from channel_state where channel = 'sms'").Scan(&paused); err != nil {
		t.Fatal(err)
	}
	if paused == nil || paused.Before(before.Add(30*time.Second)) {
		t.Errorf("the channel is paused until %v, want 30 seconds after the 429", paused)
	}
}

// The row of the channel is gone, and the provider asks for a wait that is longer
// than the lease. The pause is written, and so is the result of the call: an
// attempt that the sweeper ends would say that the message may have arrived. The
// test is the Go reviewer's.
func TestA429IsWrittenWithoutTheRowOfItsChannel(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.exec("delete from channel_state where channel = 'sms'")
	b.provider.answer(sms, delivery.Result{Kind: delivery.RateLimited, Error: "429 throttled", RetryAfter: 30 * time.Second})
	b.flush()
	cfg := quick()
	cfg.Backoff.Unit = time.Hour // no repeat while the test looks
	b.run(cfg, nil)
	if r := b.until(sms, delivery.RetryWait); r.attempts != 1 || r.maybe || r.lastError != "429 throttled" {
		t.Errorf("after a 429: %+v", r)
	}
}

// A 429 arrives, and the database fails until the lease of the row is over.
// The pause of the channel is written all the same, as soon as the database
// answers: it is about the channel, and the provider still asks for silence.
// The result is not written any more: it is too late, and the sweeper owns
// the row. The call is not made again, and the message is done with.
func TestThePauseIsWrittenAlthoughTheLeaseIsOver(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.provider.answer(sms, delivery.Result{Kind: delivery.RateLimited, Error: "429 throttled", RetryAfter: time.Minute})
	b.flush()
	db := &shaky{DB: b.db,
		failExec: map[int32]bool{1: true}, // the first try to pause the channel
		failTx:   map[int32]bool{2: true}, // the first try to write the result; the claim is the first transaction
	}
	// While the database is away, the lease runs out.
	db.onFail = func() { b.ahead.Store(int64(delivery.Lease + time.Second)) }
	before := time.Now()
	w := b.run(quick(), db)
	eventually(t, 5*time.Second, "the worker says that it is too late for the result", func() bool {
		return strings.Contains(b.log.String(), "gave up: it is too late to write the result")
	})
	var paused *time.Time
	if err := b.db.QueryRow(context.Background(), "select paused_until from channel_state where channel = 'sms'").Scan(&paused); err != nil {
		t.Fatal(err)
	}
	if paused == nil || paused.Before(before.Add(time.Minute)) || paused.After(time.Now().Add(time.Minute)) {
		t.Errorf("the channel is paused until %v, want a minute after the 429", paused)
	}
	if said := b.log.String(); strings.Contains(said, "too late to pause the channel") {
		t.Errorf("the pause was given up with the lease: %q", said)
	}
	if r := b.row(sms); r.state != delivery.Sending || r.attempts != 0 {
		t.Errorf("the row is %+v, want still claimed, for the sweeper", r)
	}
	if n := b.provider.count(); n != 1 {
		t.Errorf("the provider got %d calls, want 1", n)
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message is back in its queue: it was not acknowledged")
	}
}

// nobody is a provider that must not be called.
type nobody struct{ t *testing.T }

func (n nobody) Send(context.Context, string, sender.Message) delivery.Result {
	n.t.Error("the provider was called")
	return delivery.Result{Kind: delivery.Accepted}
}

// The time at the gate is time of the lease: what is left is looked at behind
// it.
func TestTheLeaseIsLookedAtBehindTheGate(t *testing.T) {
	gate, clock := stillLimiter(t, 20, 0)
	gate.sleep = func(ctx context.Context, d time.Duration) error { clock.add(d); return ctx.Err() }
	if err := gate.wait(context.Background()); err != nil { // the next caller waits 50 ms
		t.Fatal(err)
	}
	w := &Worker{cfg: DefaultConfig(), send: nobody{t}, log: slog.New(slog.DiscardHandler), now: clock.now, answers: map[Answer]int64{}}
	c := &consumer{w: w, gate: gate}
	c.call(context.Background(), delivery.Message{DeliveryID: "a"}, delivery.Claim{LeaseUntil: clock.now().Add(w.cfg.MinLease + 20*time.Millisecond)})
}
