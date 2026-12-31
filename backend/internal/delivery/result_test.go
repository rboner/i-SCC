package delivery

import (
	"context"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

func TestTheResultOfACall(t *testing.T) {
	cases := []struct {
		name   string
		result Result
		check  func(t *testing.T, r row, letters []letter)
	}{
		{"accepted", Result{Kind: Accepted}, func(t *testing.T, r row, letters []letter) {
			if r.state != Sent || r.attempts != 1 || r.attemptNo != 1 || r.maybe || r.finished == nil || r.lastError != nil || len(letters) != 1 {
				t.Errorf("%+v, %d messages", r, len(letters))
			}
		}},
		{"a permanent error", Result{Kind: Permanent, Error: "400"}, func(t *testing.T, r row, letters []letter) {
			if r.state != Failed || r.attempts != 1 || r.maybe || r.finished == nil || r.lastError == nil || *r.lastError != "400" || len(letters) != 1 {
				t.Errorf("%+v, %d messages", r, len(letters))
			}
		}},
		{"a retryable error", Result{Kind: Retryable, Error: "503"}, func(t *testing.T, r row, letters []letter) {
			// The wait before the first repeat: half of two seconds, and half of the rest.
			due := ceil(t0.Add(1500 * time.Millisecond))
			if r.state != RetryWait || r.attempts != 1 || r.attemptNo != 2 || r.maybe || r.finished != nil || !r.due.Equal(due) || r.lastError == nil || *r.lastError != "503" {
				t.Errorf("%+v", r)
			}
			if len(letters) != 2 {
				t.Fatalf("%d messages, want the first and the repeat", len(letters))
			}
			l := letters[1]
			if l.exchange != broker.Exchange || l.routingKey != broker.RetryQueue(broker.SMS) || l.message.AttemptNo != 2 || l.deliverAt == nil || !l.deliverAt.Equal(due) {
				t.Errorf("the message for the repeat: %+v", l)
			}
		}},
		{"no answer", Result{Kind: Unknown, Error: "timeout"}, func(t *testing.T, r row, letters []letter) {
			if r.state != RetryWait || !r.maybe || r.attempts != 1 || len(letters) != 2 {
				t.Errorf("%+v, %d messages", r, len(letters))
			}
		}},
		{"a 429 that asks for longer than the wait", Result{Kind: RateLimited, Error: "429", RetryAfter: 10 * time.Second}, func(t *testing.T, r row, letters []letter) {
			if due := ceil(t0.Add(10 * time.Second)); r.state != RetryWait || r.maybe || !r.due.Equal(due) {
				t.Errorf("%+v, want due at %v", r, due)
			}
		}},
		{"a 429 that asks for less than the wait", Result{Kind: RateLimited, Error: "429", RetryAfter: time.Second}, func(t *testing.T, r row, letters []letter) {
			if due := ceil(t0.Add(1500 * time.Millisecond)); !r.due.Equal(due) {
				t.Errorf("due at %v, want %v", r.due, due)
			}
		}},
	}
	for _, c := range cases {
		conn, campaign := open(t)
		ids := enqueue(t, conn, campaign, toPhone)
		claimed := claim(t, conn, ids[0], 1, t0)
		if !finish(t, conn, ids[0], claimed.Token, c.result, t0) {
			t.Fatalf("%s: the result was not written", c.name)
		}
		r := read(t, conn, ids[0])
		if r.token != nil || r.leaseUntil != nil {
			t.Errorf("%s: the row still has a lease", c.name)
		}
		t.Run(c.name, func(t *testing.T) { c.check(t, r, outbox(t, conn, ids[0])) })
	}
}

// A result is written only by the holder of the lease.
func TestAResultWithoutTheLeaseWritesNothing(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	claimed := claim(t, conn, ids[0], 1, t0)

	if finish(t, conn, ids[0], "00000000-0000-4000-8000-000000000000", Result{Kind: Accepted}, t0) {
		t.Error("a result with another token was written")
	}
	if r := read(t, conn, ids[0]); r.state != Sending || r.attempts != 0 {
		t.Errorf("the row after a result with another token: %+v", r)
	}
	if !finish(t, conn, ids[0], claimed.Token, Result{Kind: Accepted}, t0) {
		t.Fatal("the result of the holder was not written")
	}
	// The same result once more: the lease is gone with the first.
	if finish(t, conn, ids[0], claimed.Token, Result{Kind: Permanent, Error: "400"}, t0) {
		t.Error("a second result for one claim was written")
	}
	if r := read(t, conn, ids[0]); r.state != Sent || r.attempts != 1 {
		t.Errorf("the row after a second result: %+v", r)
	}
	if _, err := Finish(context.Background(), conn, ids[0], claimed.Token, Result{Kind: "some"}, t0, steady); err != nil {
		t.Errorf("an unknown kind of result for a claim that is over: %v, want nothing written and no error", err)
	}
}

// The first call and five repeats. The sixth call that fails ends in the
// dead letter queue, and the waits in between double.
func TestSixFailedCallsEndInTheDeadLetterQueue(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	id := ids[0]

	for n := 1; n <= 5; n++ {
		now := fail(t, conn, id, n, Result{Kind: Retryable, Error: "503"})
		r := read(t, conn, id)
		// Three quarters of 2^n seconds, with the steady half of the random half.
		want := ceil(now.Add(time.Duration(1500<<(n-1)) * time.Millisecond))
		if r.state != RetryWait || r.attempts != n || r.attemptNo != n+1 || !r.due.Equal(want) {
			t.Fatalf("after failed call %d: %+v, want retry_wait and due at %v", n, r, want)
		}
		// A message for an attempt that is over is stale, also when the row
		// waits for a repeat and is due.
		if c := claim(t, conn, id, n, r.due); c.Outcome != Stale {
			t.Fatalf("the message of attempt %d after the row moved on: %s, want stale", n, c.Outcome)
		}
	}
	// The sixth call gets no answer: dead, and it may have arrived.
	now := fail(t, conn, id, 6, Result{Kind: Unknown, Error: "timeout"})
	r := read(t, conn, id)
	if r.state != Dead || r.attempts != 6 || r.attemptNo != 6 || !r.maybe || r.finished == nil || !r.finished.Equal(now) || r.lastError == nil || *r.lastError != "timeout" {
		t.Errorf("after the sixth failed call: %+v", r)
	}
	letters := outbox(t, conn, id)
	if len(letters) != 7 {
		t.Fatalf("%d messages, want the first, five repeats and the dead letter", len(letters))
	}
	last := letters[6]
	want := deadLetter{Message: Message{DeliveryID: id, Channel: broker.SMS, AttemptNo: 6}, Attempts: 6, LastError: "timeout"}
	if last.exchange != broker.DeadLetterExchange || last.routingKey != broker.DeadLetterQueue(broker.SMS) || last.message != want || last.deliverAt != nil {
		t.Errorf("the dead letter: %+v", last)
	}
	if c := claim(t, conn, id, 6, now.Add(time.Hour)); c.Outcome != Stale {
		t.Errorf("a claim of a dead row: %s, want stale", c.Outcome)
	}
}

// The row says why its last call failed, also when that call gave no reason. A
// row that is sent keeps the reason of the call before.
func TestTheReasonOfTheLastCall(t *testing.T) {
	for kind, want := range map[string]string{Permanent: Permanent, Retryable: Retryable, Accepted: "503"} {
		conn, campaign := open(t)
		id := enqueue(t, conn, campaign, toPhone)[0]
		fail(t, conn, id, 1, Result{Kind: Retryable, Error: "503"})
		fail(t, conn, id, 2, Result{Kind: kind})
		if r := read(t, conn, id); r.lastError == nil || *r.lastError != want {
			t.Errorf("%s without a reason after a 503: %+v, want %q", kind, r, want)
		}
	}
}

// The wait before repeat n lies between half of 2^n seconds and 2^n seconds.
func TestTheWaitBeforeARepeat(t *testing.T) {
	for n, seconds := range map[int]int{1: 2, 2: 4, 3: 8, 4: 16, 5: 32} {
		whole := time.Duration(seconds) * time.Second
		shortest := Backoff{Unit: time.Second, Random: func() float64 { return 0 }}.wait(n)
		longest := Backoff{Unit: time.Second, Random: func() float64 { return 0.999999 }}.wait(n)
		if shortest != whole/2 || longest >= whole || longest < whole-time.Millisecond {
			t.Errorf("repeat %d: between %v and %v, want from %v up to %v", n, shortest, longest, whole/2, whole)
		}
	}
	// A test makes the unit short.
	if got := (Backoff{Unit: time.Millisecond, Random: func() float64 { return 0 }}).wait(3); got != 4*time.Millisecond {
		t.Errorf("repeat 3 with a unit of a millisecond: %v", got)
	}
}

// A permanent error ends in failed in whichever attempt it comes, and
// nothing goes to the dead letter queue for it.
func TestAPermanentErrorAfterARepeat(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	fail(t, conn, ids[0], 1, Result{Kind: Retryable, Error: "503"})
	fail(t, conn, ids[0], 2, Result{Kind: Permanent, Error: "400"})
	r := read(t, conn, ids[0])
	if r.state != Failed || r.attempts != 2 || r.lastError == nil || *r.lastError != "400" {
		t.Errorf("%+v", r)
	}
	for _, l := range outbox(t, conn, ids[0]) {
		if l.exchange == broker.DeadLetterExchange {
			t.Errorf("a failed row has a dead letter: %+v", l)
		}
	}
}

// "It may have arrived" is never taken back, also not by a later failure
// that is certain.
func TestTheMarkOutlivesALaterFailure(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	fail(t, conn, id, 1, Result{Kind: Unknown, Error: "timeout"})
	fail(t, conn, id, 2, Result{Kind: Retryable, Error: "503"})
	if r := read(t, conn, id); !r.maybe || r.state != RetryWait {
		t.Errorf("after a timeout and then a 503: %+v, want the mark still set", r)
	}
	fail(t, conn, id, 3, Result{Kind: Permanent, Error: "400"})
	if r := read(t, conn, id); !r.maybe || r.state != Failed {
		t.Errorf("after a permanent error: %+v, want failed with the mark still set", r)
	}
}

// A worker that forgets to say how its call ended must not send the message
// again: a result without a kind is an error, and the row keeps its lease.
func TestAnUnknownKindOfResultForALiveClaim(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	c := claim(t, conn, id, 1, t0)
	if written, err := Finish(context.Background(), conn, id, c.Token, Result{}, t0, steady); err == nil || written {
		t.Errorf("a result without a kind: written %v, %v; want an error", written, err)
	}
	if r := read(t, conn, id); r.state != Sending || r.attempts != 0 {
		t.Errorf("the row after a result without a kind: %+v", r)
	}
}

// An answer of the provider that was cut in the middle of a letter must not
// keep the result from being written.
func TestAnErrorTextThatCannotBeStored(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	c := claim(t, conn, id, 1, t0)
	finish(t, conn, id, c.Token, Result{Kind: Permanent, Error: "k\xc3 and a \x00"}, t0)
	r := read(t, conn, id)
	if r.state != Failed || r.lastError == nil || *r.lastError != "k? and a " {
		t.Errorf("the row: %+v, last error %v", r, r.lastError)
	}
}

func TestAPauseOnlyGetsLonger(t *testing.T) {
	ctx := context.Background()
	conn, _ := open(t)
	paused := func() *time.Time {
		t.Helper()
		var until *time.Time
		if err := conn.QueryRow(ctx, "select paused_until from channel_state where channel = 'sms'").Scan(&until); err != nil {
			t.Fatal(err)
		}
		return until
	}
	if paused() != nil {
		t.Fatal("the channel starts paused")
	}
	for _, step := range []struct{ to, want time.Duration }{{30 * time.Second, 30 * time.Second}, {10 * time.Second, 30 * time.Second}, {60 * time.Second, 60 * time.Second}} {
		if err := PauseChannel(ctx, conn, broker.SMS, t0.Add(step.to)); err != nil {
			t.Fatal(err)
		}
		if got := paused(); got == nil || !got.Equal(t0.Add(step.want)) {
			t.Errorf("after a pause until +%v the channel is paused until %v, want +%v", step.to, got, step.want)
		}
	}
	// The other channel is not touched.
	var other *time.Time
	if err := conn.QueryRow(ctx, "select paused_until from channel_state where channel = 'email'").Scan(&other); err != nil || other != nil {
		t.Errorf("the e-mail channel is paused until %v, %v", other, err)
	}
}

// Without the row of its channel a pause would change nothing, and every worker
// would go on calling. A channel that does not exist has none.
func TestAPauseMakesTheRowOfItsChannel(t *testing.T) {
	ctx := context.Background()
	conn, _ := open(t)
	if _, err := conn.Exec(ctx, "delete from channel_state where channel = 'sms'"); err != nil {
		t.Fatal(err)
	}
	if err := PauseChannel(ctx, conn, broker.SMS, t0); err != nil {
		t.Fatal(err)
	}
	var until time.Time
	if err := conn.QueryRow(ctx, "select paused_until from channel_state where channel = 'sms'").Scan(&until); err != nil || !until.Equal(t0) {
		t.Errorf("the channel is paused until %v, %v; want %v", until, err, t0)
	}
	if err := PauseChannel(ctx, conn, "push", t0); err == nil {
		t.Error("a channel that does not exist was paused")
	}
}

// A change of state and the message it needs are one step. When the message
// cannot be written, the state does not change either.
func TestAResultAndItsMessageAreOneStep(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	claimed := claim(t, conn, ids[0], 1, t0)

	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "alter table outbox rename to outbox_gone"); err != nil {
		t.Fatal(err)
	}
	written, err := Finish(ctx, tx, ids[0], claimed.Token, Result{Kind: Retryable, Error: "503"}, t0, steady)
	if err == nil || written {
		t.Fatalf("a result whose message cannot be written: written %v, %v; want an error", written, err)
	}
	var state string
	var attempts int
	if err := tx.QueryRow(ctx, "select state, attempts from deliveries where id = $1", ids[0]).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	if state != Sending || attempts != 0 {
		t.Errorf("the row is %s with %d attempts, although its message was not written", state, attempts)
	}
}
