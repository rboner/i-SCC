package delivery

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// The two numbers of docs/delivery-states.md. The tests below use the
// constants, so without this a changed number would pass them all.
func TestTheLeaseAndTheNumberOfCalls(t *testing.T) {
	if Lease != 20*time.Second {
		t.Errorf("a lease lasts %v, the plan says 20 seconds", Lease)
	}
	if MaxCalls != 6 {
		t.Errorf("a row gets %d calls, the plan says a first one and five repeats", MaxCalls)
	}
}

func TestAClaimTakesTheRow(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toMail)
	now := t0.Add(time.Second)

	c, err := ClaimDelivery(context.Background(), conn, Message{DeliveryID: ids[0], Channel: broker.Email, AttemptNo: 1}, now)
	if err != nil {
		t.Fatal(err)
	}
	if c.Outcome != Claimed || c.Token == "" || c.Channel != broker.Email || c.Address != mail || c.Subject != "Offer" || c.Body != "hello" || !c.LeaseUntil.Equal(now.Add(Lease)) {
		t.Fatalf("the claim: %+v", c)
	}
	r := read(t, conn, ids[0])
	if r.state != Sending || r.token == nil || *r.token != c.Token || r.leaseUntil == nil || !r.leaseUntil.Equal(now.Add(Lease)) || r.lastAttempt == nil || !r.lastAttempt.Equal(now) || r.attempts != 0 {
		t.Errorf("the row after the claim: %+v", r)
	}
	// The same message a second time: the row is taken, so the message is stale.
	if again := claim(t, conn, ids[0], 1, now); again.Outcome != Stale {
		t.Errorf("a second claim with the same message: %s, want stale", again.Outcome)
	}
}

// A message that does not ask for the row's next attempt is dropped. It must
// never be an error: an error would keep the message in the queue for ever.
func TestAStaleMessage(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	// Only the first of these has a row: the others are worth a line in a log.
	for name, m := range map[string]Message{
		"another attempt than the row's next": {DeliveryID: ids[0], AttemptNo: 2},
		"a row that does not exist":           {DeliveryID: "00000000-0000-4000-8000-000000000000", AttemptNo: 1},
		"an id that cannot be one":            {DeliveryID: "'; drop table deliveries; --", AttemptNo: 1},
		"no id":                               {AttemptNo: 1},
	} {
		c, err := ClaimDelivery(context.Background(), conn, m, t0)
		if err != nil || c.Outcome != Stale {
			t.Errorf("%s: %s, %v; want stale and no error", name, c.Outcome, err)
		}
		if want := m.DeliveryID != ids[0]; c.Missing != want {
			t.Errorf("%s: missing is %v, want %v", name, c.Missing, want)
		}
	}
	if r := read(t, conn, ids[0]); r.state != Queued || r.token != nil {
		t.Errorf("a stale message changed the row: %+v", r)
	}
}

// A paused channel, or a row that is not due, changes nothing in the row.
func TestAClaimThatHasToWait(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)

	until := t0.Add(30 * time.Second)
	if err := PauseChannel(ctx, conn, broker.SMS, until); err != nil {
		t.Fatal(err)
	}
	c := claim(t, conn, ids[0], 1, t0.Add(time.Second))
	if c.Outcome != Wait || !c.Until.Equal(until) || c.Early {
		t.Errorf("a claim on a paused channel: %+v, want wait until the end of the pause", c)
	}
	if r := read(t, conn, ids[0]); r.state != Queued || r.token != nil {
		t.Errorf("the row after a claim that has to wait: %+v", r)
	}
	// The pause is over at the moment it names.
	c = claim(t, conn, ids[0], 1, until)
	if c.Outcome != Claimed {
		t.Fatalf("a claim at the end of the pause: %s", c.Outcome)
	}

	// After a failed call the row is due later. A message that comes before
	// that is early: the broker should have held it.
	finish(t, conn, ids[0], c.Token, Result{Kind: Retryable, Error: "500"}, until)
	due := read(t, conn, ids[0]).due
	c = claim(t, conn, ids[0], 2, due.Add(-time.Millisecond))
	if c.Outcome != Wait || !c.Until.Equal(due) || !c.Early {
		t.Errorf("a claim a millisecond before the row is due: %+v, want an early wait until %v", c, due)
	}
	if c = claim(t, conn, ids[0], 2, due); c.Outcome != Claimed {
		t.Errorf("a claim at the moment the row is due: %s", c.Outcome)
	}
}

// A repeat comes at once, although its row is due later, and the channel is
// paused as well, as after a 429. The claim says both: wait until the later
// of the two moments, and the message was early.
func TestAnEarlyMessageOnAPausedChannel(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	fail(t, conn, id, 1, Result{Kind: Retryable, Error: "503"})
	due := read(t, conn, id).due // a second and a half after t0
	for what, c := range map[string]struct {
		paused time.Time
		now    time.Time
		until  time.Time
		early  bool
	}{
		"the pause ends before the row is due":  {t0.Add(time.Second), t0, due, true},
		"the pause ends after the row is due":   {t0.Add(10 * time.Second), t0, t0.Add(10 * time.Second), true},
		"the row is due and the channel paused": {t0.Add(10 * time.Second), due, t0.Add(10 * time.Second), false},
	} {
		exec(t, conn, "update channel_state set paused_until = $1 where channel = 'sms'", c.paused)
		got, err := ClaimDelivery(ctx, conn, Message{DeliveryID: id, Channel: broker.SMS, AttemptNo: 2}, c.now)
		if err != nil || got.Outcome != Wait || !got.Until.Equal(c.until) || got.Early != c.early {
			t.Errorf("%s: %+v, %v; want a wait until %v, early %v", what, got, err, c.until, c.early)
		}
	}
}

// Two workers get the same message at the same moment. One takes the row,
// and for the other the message is stale: one call, not two.
func TestTwoClaimsAtTheSameMoment(t *testing.T) {
	conn, campaign := open(t)
	m := Message{DeliveryID: enqueue(t, conn, campaign, toPhone)[0], Channel: broker.SMS, AttemptNo: 1}
	expect := func(ctx context.Context, db DB, want string) {
		if c, err := ClaimDelivery(ctx, db, m, t0); err != nil || c.Outcome != want {
			t.Errorf("claim: %q, %v; want %s", c.Outcome, err, want)
		}
	}
	whileHeld(t, conn,
		func(tx pgx.Tx) { expect(context.Background(), tx, Claimed) },
		func(ctx context.Context, db DB) { expect(ctx, db, Stale) })
}

// How much of a lease is left is asked of the wall clock: the worker
// compares the end of its lease with the time of day, as the sweeper of
// another worker does with the row. A time that Go has just read carries a
// second clock, which stops while the machine sleeps and which shows in the
// text of the time as "m=".
func TestALeaseIsAMomentOnTheWallClock(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	// A day on, because the row of the test is due at a fixed moment of today;
	// the second clock goes along.
	now := time.Now().Add(24 * time.Hour)
	if !strings.Contains(now.String(), " m=") {
		t.Fatal("the time of this test carries no second clock, so the test shows nothing")
	}
	c := claim(t, conn, id, 1, now)
	if c.Outcome != Claimed || strings.Contains(c.LeaseUntil.String(), " m=") || !c.LeaseUntil.Equal(now.Add(Lease)) {
		t.Errorf("the claim: %s, with a lease until %v", c.Outcome, c.LeaseUntil)
	}
}

// A look tells a stale message from one whose turn it is, without changing
// the row, and agrees with what a claim would say.
func TestALookAtAMessage(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)
	look := func(what string, m Message, stale, missing bool) {
		t.Helper()
		gotStale, gotMissing, err := Look(ctx, conn, m)
		if err != nil || gotStale != stale || gotMissing != missing {
			t.Errorf("%s: stale %v, missing %v, %v; want stale %v, missing %v", what, gotStale, gotMissing, err, stale, missing)
		}
	}
	first := Message{DeliveryID: ids[0], Channel: broker.SMS, AttemptNo: 1}
	look("the next attempt of a queued row", first, false, false)
	look("another attempt", Message{DeliveryID: ids[0], AttemptNo: 2}, true, false)
	look("a row that does not exist", Message{DeliveryID: "00000000-0000-4000-8000-000000000000", AttemptNo: 1}, true, true)
	look("an id that cannot be one", Message{DeliveryID: "'; drop table deliveries; --", AttemptNo: 1}, true, true)
	if r := read(t, conn, ids[0]); r.state != Queued || r.token != nil {
		t.Errorf("a look changed the row: %+v", r)
	}

	// A row in sending waits for no attempt, although the number is right.
	c := claim(t, conn, ids[0], 1, t0)
	look("a row that is claimed", first, true, false)
	// A row that waits for its repeat is looked at like a queued one.
	finish(t, conn, ids[0], c.Token, Result{Kind: Retryable, Error: "503"}, t0)
	look("the old attempt of a row that waits for a repeat", first, true, false)
	look("the repeat of a row that waits for it", Message{DeliveryID: ids[0], AttemptNo: 2}, false, false)
	// A final state.
	mail := claim(t, conn, ids[1], 1, t0)
	finish(t, conn, ids[1], mail.Token, Result{Kind: Accepted}, t0)
	look("a row that was sent", Message{DeliveryID: ids[1], AttemptNo: 1}, true, false)
}
