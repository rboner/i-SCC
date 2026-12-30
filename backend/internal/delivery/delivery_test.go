package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// A moment with a fraction of a millisecond, so that a time that is cut to
// whole milliseconds shows.
var t0 = time.Date(2026, 12, 30, 9, 0, 0, 123_456_000, time.UTC)

// ceil rounds a moment up to a whole millisecond, as the next attempt is.
func ceil(t time.Time) time.Time {
	if whole := t.Truncate(time.Millisecond); !whole.Equal(t) {
		return whole.Add(time.Millisecond)
	}
	return t
}

// Half way between the shortest and the longest wait.
var steady = Backoff{Unit: time.Second, Random: func() float64 { return 0.5 }}

const (
	phone = "905321110001"
	mail  = "one@example.com"
)

// open returns a migrated database of this test with one customer who has
// consented on both channels, and a campaign that is a draft.
func open(t *testing.T) (conn *pgx.Conn, campaign int64) {
	t.Helper()
	ctx := context.Background()
	conn = testdb.Connect(t, testdb.New(t))
	if err := store.Migrate(ctx, conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	exec(t, conn, "insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email) values (1, 'Test', '1990-01-01', 'tr', 'standard', $1, $2)", phone, mail)
	exec(t, conn, "insert into channel_consents (channel, address, allowed) values ('sms', $1, true), ('email', $2, true)", phone, mail)
	return conn, newCampaign(t, conn)
}

func newCampaign(t *testing.T, conn *pgx.Conn) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRow(context.Background(), "insert into campaigns (brief, status) values ('brief', 'draft') returning id").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func exec(t *testing.T, conn *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

var (
	toPhone = Recipient{CustomerID: 1, Channel: broker.SMS, Address: phone, Body: "hello"}
	toMail  = Recipient{CustomerID: 1, Channel: broker.Email, Address: mail, Subject: "Offer", Body: "hello"}
)

// enqueue approves a campaign for the recipients and returns the ids of the
// rows, in the order of the recipients.
func enqueue(t *testing.T, conn *pgx.Conn, campaign int64, recipients ...Recipient) []string {
	t.Helper()
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := Enqueue(ctx, tx, campaign, recipients, t0); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(recipients))
	for i, r := range recipients {
		if err := conn.QueryRow(ctx, "select id::text from deliveries where campaign_id = $1 and channel = $2 and address = $3", campaign, r.Channel, r.Address).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

type row struct {
	state       string
	attempts    int
	attemptNo   int
	maybe       bool
	due         time.Time
	lastAttempt *time.Time
	finished    *time.Time
	token       *string
	leaseUntil  *time.Time
	lastError   *string
}

func read(t *testing.T, conn *pgx.Conn, id string) row {
	t.Helper()
	var r row
	err := conn.QueryRow(context.Background(),
		`select state, attempts, attempt_no, maybe_delivered, next_attempt_at, last_attempt_at, finished_at, lease_token::text, lease_until, last_error
		 from deliveries where id = $1`, id).
		Scan(&r.state, &r.attempts, &r.attemptNo, &r.maybe, &r.due, &r.lastAttempt, &r.finished, &r.token, &r.leaseUntil, &r.lastError)
	if err != nil {
		t.Fatalf("read delivery %s: %v", id, err)
	}
	return r
}

type letter struct {
	exchange   string
	routingKey string
	message    deadLetter // a plain message leaves the last two fields empty
	deliverAt  *time.Time
}

// outbox returns the messages written for a row, oldest first.
func outbox(t *testing.T, conn *pgx.Conn, id string) []letter {
	t.Helper()
	rows, err := conn.Query(context.Background(), "select exchange, routing_key, payload, deliver_at from outbox where delivery_id = $1 order by id", id)
	if err != nil {
		t.Fatal(err)
	}
	letters, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (letter, error) {
		var l letter
		var payload []byte
		if err := r.Scan(&l.exchange, &l.routingKey, &payload, &l.deliverAt); err != nil {
			return l, err
		}
		return l, json.Unmarshal(payload, &l.message)
	})
	if err != nil {
		t.Fatal(err)
	}
	return letters
}

func claim(t *testing.T, conn *pgx.Conn, id string, attemptNo int, now time.Time) Claim {
	t.Helper()
	c, err := ClaimDelivery(context.Background(), conn, Message{DeliveryID: id, Channel: broker.SMS, AttemptNo: attemptNo}, now)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	return c
}

func finish(t *testing.T, conn *pgx.Conn, id, token string, r Result, now time.Time) bool {
	t.Helper()
	written, err := Finish(context.Background(), conn, id, token, r, now, steady)
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	return written
}

func status(t *testing.T, conn *pgx.Conn, campaign int64) string {
	t.Helper()
	var s string
	if err := conn.QueryRow(context.Background(), "select status from campaigns where id = $1", campaign).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEnqueueWritesARowAndItsMessageForEveryRecipient(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)

	for i, channel := range []string{broker.SMS, broker.Email} {
		r := read(t, conn, ids[i])
		if r.state != Queued || r.attempts != 0 || r.attemptNo != 1 || r.maybe || !r.due.Equal(t0) || r.finished != nil || r.token != nil {
			t.Errorf("the %s row after the approval: %+v", channel, r)
		}
		letters := outbox(t, conn, ids[i])
		if len(letters) != 1 {
			t.Fatalf("the %s row has %d messages, want 1", channel, len(letters))
		}
		want := Message{DeliveryID: ids[i], Channel: channel, AttemptNo: 1}
		if l := letters[0]; l.exchange != broker.Exchange || l.routingKey != broker.SendQueue(channel) || l.message.Message != want || l.deliverAt != nil {
			t.Errorf("the message of the %s row: %+v", channel, l)
		}
	}
	if got := status(t, conn, campaign); got != "sending" {
		t.Errorf("the campaign is %s, want sending", got)
	}

	// The same campaign cannot be approved a second time.
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Another address, so that only the state of the campaign stands in the way.
	later := Recipient{CustomerID: 1, Channel: broker.SMS, Address: "905321110002", Body: "hello"}
	if err := Enqueue(ctx, tx, campaign, []Recipient{later}, t0); err == nil {
		t.Error("a campaign that is being sent was enqueued again")
	}
}

// Either every row and every message is written, or nothing is.
func TestEnqueueIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	try := func(what string, before string, recipients ...Recipient) {
		t.Helper()
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if before != "" {
			if _, err := tx.Exec(ctx, before); err != nil {
				t.Fatal(err)
			}
		}
		if err := Enqueue(ctx, tx, campaign, recipients, t0); err == nil {
			t.Errorf("%s: Enqueue reported no error", what)
		}
		_ = tx.Rollback(ctx)
		var rows, letters int
		if err := conn.QueryRow(ctx, "select (select count(*) from deliveries), (select count(*) from outbox)").Scan(&rows, &letters); err != nil {
			t.Fatal(err)
		}
		if rows != 0 || letters != 0 || status(t, conn, campaign) != "draft" {
			t.Errorf("%s: %d rows and %d messages are left, and the campaign is %s", what, rows, letters, status(t, conn, campaign))
		}
	}
	try("no recipient", "")
	try("one address twice", "", toPhone, toPhone)
	// The message cannot be written: the row and the state of the campaign
	// must not stay without it.
	try("an outbox that cannot be written", "alter table outbox rename to outbox_gone", toPhone, toMail)
}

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

// Consent is read at the claim. Withdrawn before it: the row is skipped and
// no call is made. Withdrawn after it: the message goes.
func TestConsentIsReadAtTheClaim(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)

	exec(t, conn, "update channel_consents set allowed = false where channel = 'sms'")
	if c := claim(t, conn, ids[0], 1, t0); c.Outcome != Closed || c.Token != "" {
		t.Fatalf("a claim after consent was withdrawn: %+v, want closed", c)
	}
	r := read(t, conn, ids[0])
	if r.state != Skipped || r.finished == nil || !r.finished.Equal(t0) || r.token != nil || r.attempts != 0 {
		t.Errorf("the row after consent was withdrawn: %+v", r)
	}
	if why(r) != NoConsent {
		t.Errorf("why the row was skipped: %q, want %s", why(r), NoConsent)
	}
	if c := claim(t, conn, ids[0], 1, t0); c.Outcome != Stale {
		t.Errorf("a claim of a skipped row: %s, want stale", c.Outcome)
	}

	// The e-mail is claimed first, and consent goes afterwards.
	c, err := ClaimDelivery(context.Background(), conn, Message{DeliveryID: ids[1], Channel: broker.Email, AttemptNo: 1}, t0)
	if err != nil || c.Outcome != Claimed {
		t.Fatalf("the claim of the e-mail: %+v, %v", c, err)
	}
	exec(t, conn, "delete from channel_consents where channel = 'email'")
	if !finish(t, conn, ids[1], c.Token, Result{Kind: Accepted}, t0) {
		t.Error("the result of a call that was claimed before consent went was not written")
	}
	if r := read(t, conn, ids[1]); r.state != Sent {
		t.Errorf("the e-mail is %s, want sent", r.state)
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

// Consent comes before the pause: a customer who withdrew consent is skipped
// now, not when the channel opens again.
func TestConsentComesBeforeThePause(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	if err := PauseChannel(context.Background(), conn, broker.SMS, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	exec(t, conn, "update channel_consents set allowed = false where channel = 'sms'")
	if c := claim(t, conn, ids[0], 1, t0); c.Outcome != Closed {
		t.Errorf("a claim without consent on a paused channel: %s, want closed", c.Outcome)
	}
}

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

// fail claims attempt n of a row at the moment it is due and writes a result.
func fail(t *testing.T, conn *pgx.Conn, id string, n int, r Result) time.Time {
	t.Helper()
	now := read(t, conn, id).due
	c := claim(t, conn, id, n, now)
	if c.Outcome != Claimed {
		t.Fatalf("the claim of attempt %d: %s", n, c.Outcome)
	}
	if !finish(t, conn, id, c.Token, r, now) {
		t.Fatalf("the result of attempt %d was not written", n)
	}
	return now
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

// A lease that ran out: the worker may have called, so the attempt counts and
// the row may have arrived. What the old worker writes afterwards changes
// nothing, also when another worker holds the row by then.
func TestALeaseThatRanOut(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	id := ids[0]
	old := claim(t, conn, id, 1, t0)

	if n, err := SweepLeases(ctx, conn, t0.Add(Lease), steady); err != nil || n != 0 {
		t.Fatalf("a sweep at the end of the lease ended %d attempts, %v; the lease runs out after that moment", n, err)
	}
	later := t0.Add(Lease + time.Second)
	if n, err := SweepLeases(ctx, conn, later, steady); err != nil || n != 1 {
		t.Fatalf("a sweep after the lease ended %d attempts, %v; want 1", n, err)
	}
	r := read(t, conn, id)
	if r.state != RetryWait || r.attempts != 1 || r.attemptNo != 2 || !r.maybe || r.token != nil || r.lastError == nil {
		t.Errorf("the row after the sweep: %+v", r)
	}
	if letters := outbox(t, conn, id); len(letters) != 2 || letters[1].routingKey != broker.RetryQueue(broker.SMS) || letters[1].message.AttemptNo != 2 {
		t.Errorf("the messages after the sweep: %+v", letters)
	}
	if n, err := SweepLeases(ctx, conn, later, steady); err != nil || n != 0 {
		t.Errorf("a second sweep ended %d attempts, %v", n, err)
	}

	// Another worker takes the repeat. Then the old one comes back with its result.
	second := claim(t, conn, id, 2, r.due)
	if second.Outcome != Claimed {
		t.Fatalf("the claim of the repeat: %s", second.Outcome)
	}
	if finish(t, conn, id, old.Token, Result{Kind: Accepted}, r.due) {
		t.Error("the worker that lost its lease wrote a result")
	}
	if now := read(t, conn, id); now.state != Sending || now.token == nil || *now.token != second.Token || now.attempts != 1 {
		t.Errorf("the row after the late result: %+v", now)
	}
	if !finish(t, conn, id, second.Token, Result{Kind: Accepted}, r.due) {
		t.Error("the holder of the lease could not write its result")
	}
	// Sent, and the mark stays: it is never cleared.
	if now := read(t, conn, id); now.state != Sent || !now.maybe {
		t.Errorf("the row at the end: %+v", now)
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

// A campaign is complete when it has no open row. A dead row does not keep
// it open; a row that waits for a repeat does.
func TestACampaignIsCompleteWithoutAnOpenRow(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)
	other := newCampaign(t, conn)

	complete := func() int {
		t.Helper()
		n, err := CompleteCampaigns(ctx, conn)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := complete(); n != 0 || status(t, conn, campaign) != "sending" {
		t.Fatalf("with two queued rows %d campaigns were completed", n)
	}
	fail(t, conn, ids[0], 1, Result{Kind: Retryable, Error: "503"})
	c, err := ClaimDelivery(ctx, conn, Message{DeliveryID: ids[1], Channel: broker.Email, AttemptNo: 1}, t0)
	if err != nil || c.Outcome != Claimed {
		t.Fatal(c.Outcome, err)
	}
	if n := complete(); n != 0 {
		t.Fatalf("with a row in retry_wait and one in sending %d campaigns were completed", n)
	}
	finish(t, conn, ids[1], c.Token, Result{Kind: Accepted}, t0)
	if n := complete(); n != 0 {
		t.Fatalf("with a row in retry_wait %d campaigns were completed", n)
	}
	for n := 2; n <= 6; n++ {
		fail(t, conn, ids[0], n, Result{Kind: Retryable, Error: "503"})
	}
	if state := read(t, conn, ids[0]).state; state != Dead {
		t.Fatalf("the SMS is %s, want dead", state)
	}
	if n := complete(); n != 1 || status(t, conn, campaign) != "completed" {
		t.Errorf("with one sent and one dead row %d campaigns were completed, and the campaign is %s", n, status(t, conn, campaign))
	}
	if n := complete(); n != 0 {
		t.Errorf("a second check completed %d campaigns", n)
	}
	// A draft is not touched.
	if got := status(t, conn, other); got != "draft" {
		t.Errorf("the draft is %s", got)
	}
}

// What one line of SQL can say about a delivery, the table says itself.
func TestTheDatabaseKeepsTheShapeOfADelivery(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	const (
		checkViolation  = "23514"
		uniqueViolation = "23505"
	)
	refused := func(what, code, sql string, args ...any) {
		t.Helper()
		_, err := conn.Exec(ctx, sql, args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != code {
			t.Errorf("%s: %v, want the database to refuse it with %s", what, err, code)
		}
	}
	refused("a second row for one address in one campaign", uniqueViolation,
		"insert into deliveries (campaign_id, customer_id, channel, address, body, next_attempt_at) values ($1, 1, 'sms', $2, 'again', now())", campaign, phone)
	refused("a seventh call", checkViolation, "update deliveries set attempts = 7 where id = $1", ids[0])
	refused("an attempt number of zero", checkViolation, "update deliveries set attempt_no = 0 where id = $1", ids[0])
	refused("a state that does not exist", checkViolation, "update deliveries set state = 'lost' where id = $1", ids[0])
	refused("a final state without its time", checkViolation, "update deliveries set state = 'sent' where id = $1", ids[0])
	refused("an open state with the time of an end", checkViolation, "update deliveries set finished_at = now() where id = $1", ids[0])
	refused("sending without a lease", checkViolation, "update deliveries set state = 'sending' where id = $1", ids[0])
	refused("a lease without sending", checkViolation, "update deliveries set lease_token = gen_random_uuid(), lease_until = now() where id = $1", ids[0])
	refused("a lease without its end", checkViolation, "update deliveries set state = 'sending', lease_token = gen_random_uuid() where id = $1", ids[0])
	refused("an SMS with a subject", checkViolation, "update deliveries set subject = 'Offer' where id = $1", ids[0])
	refused("a channel that does not exist", checkViolation, "update deliveries set channel = 'push' where id = $1", ids[0])
	refused("a pause for a channel that does not exist", checkViolation, "insert into channel_state (channel) values ('push')")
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

// whileHeld runs hold in an open transaction and wait on a second connection.
// It commits the first once PostgreSQL reports that the second one waits for
// a lock. The tests above make their calls one after the other on one
// connection; what keeps two workers apart only shows with two.
func whileHeld(t *testing.T, conn *pgx.Conn, hold func(pgx.Tx), wait func(context.Context, DB)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	url := conn.Config().ConnString()
	second, watcher := testdb.Connect(t, url), testdb.Connect(t, url)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	hold(tx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		wait(ctx, second)
	}()
	waiting := false
	for i := 0; i < 100 && !waiting; i++ {
		time.Sleep(20 * time.Millisecond)
		if err := watcher.QueryRow(ctx, "select exists (select 1 from pg_stat_activity where datname = current_database() and wait_event_type = 'Lock')").Scan(&waiting); err != nil {
			t.Error(err)
			break
		}
	}
	if !waiting {
		t.Error("the second connection did not wait for the lock of the first")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Error(err)
	}
	<-done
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

// The old worker comes back with its result while the sweeper is ending the
// same attempt. It has to wait, and then finds that the lease is gone.
func TestAResultWhileTheSweeperEndsTheAttempt(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	c := claim(t, conn, id, 1, t0)
	late := t0.Add(Lease + time.Second)
	whileHeld(t, conn,
		func(tx pgx.Tx) {
			if n, err := SweepLeases(context.Background(), tx, late, steady); err != nil || n != 1 {
				t.Errorf("sweep: %d, %v; want 1", n, err)
			}
		},
		func(ctx context.Context, db DB) {
			if written, err := Finish(ctx, db, id, c.Token, Result{Kind: Accepted}, late, steady); err != nil || written {
				t.Errorf("the late result: written %v, %v; want nothing written", written, err)
			}
		})
	if r := read(t, conn, id); r.state != RetryWait || r.attempts != 1 || r.attemptNo != 2 {
		t.Errorf("the row after both: %+v, want what the sweeper wrote", r)
	}
}

// A second sweeper does not wait for a row the first one holds, and does not
// end the attempt a second time: it passes the row over.
func TestTwoSweepersAtTheSameMoment(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	claim(t, conn, id, 1, t0)
	late := t0.Add(Lease + time.Second)
	second := testdb.Connect(t, conn.Config().ConnString())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if n, err := SweepLeases(ctx, tx, late, steady); err != nil || n != 1 {
		t.Fatalf("the first sweep: %d, %v; want 1", n, err)
	}
	if n, err := SweepLeases(ctx, second, late, steady); err != nil || n != 0 {
		t.Errorf("the second sweep: %d, %v; want 0, and at once", n, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := read(t, conn, id); r.attempts != 1 || r.attemptNo != 2 {
		t.Errorf("the row after two sweepers: %+v, want one attempt ended", r)
	}
}

// A sweep takes at most a hundred rows, and its caller runs it again.
func TestASweepTakesAHundredRowsAtMost(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	recipients := make([]Recipient, 101)
	for i := range recipients {
		recipients[i] = Recipient{CustomerID: 1, Channel: broker.SMS, Address: "9053211" + string(rune('0'+i/100)) + string(rune('0'+i/10%10)) + string(rune('0'+i%10)) + "00", Body: "hello"}
	}
	enqueue(t, conn, campaign, recipients...)
	// Every row is in sending with a lease that has run out.
	exec(t, conn, "update deliveries set state = 'sending', lease_token = gen_random_uuid(), lease_until = $1", t0)
	late := t0.Add(time.Second)
	for i, want := range []int{100, 1, 0} {
		if n, err := SweepLeases(ctx, conn, late, steady); err != nil || n != want {
			t.Fatalf("sweep %d ended %d attempts, %v; want %d", i+1, n, err, want)
		}
	}
}

// Taking a dead row out of the dead letter queue locks its campaign. A
// completion check at that moment waits, and then sees the row that is open
// again.
func TestACampaignIsNotCompletedWhileARowIsPutBack(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	for n := 1; n <= 6; n++ {
		fail(t, conn, id, n, Result{Kind: Retryable, Error: "503"})
	}
	whileHeld(t, conn,
		func(tx pgx.Tx) {
			ctx := context.Background()
			// What a redrive does to the row, by hand: the redrive is not written yet.
			if _, err := tx.Exec(ctx, "select 1 from campaigns where id = $1 for update", campaign); err != nil {
				t.Error(err)
			}
			if _, err := tx.Exec(ctx, "update deliveries set state = 'queued', attempts = 0, attempt_no = attempt_no + 1, finished_at = null where id = $1", id); err != nil {
				t.Error(err)
			}
		},
		func(ctx context.Context, db DB) {
			if n, err := CompleteCampaigns(ctx, db); err != nil || n != 0 {
				t.Errorf("the check completed %d campaigns, %v; want none", n, err)
			}
		})
	if got := status(t, conn, campaign); got != "sending" {
		t.Errorf("the campaign is %s, although a row is queued again", got)
	}
}

// why returns the last error of a row, or nothing when it has none.
func why(r row) string {
	if r.lastError == nil {
		return ""
	}
	return *r.lastError
}

// The customer has another number now, and consent for the old one is still
// there. The row is skipped, and it does not say that consent was withdrawn.
func TestAnAddressThatIsNoLongerTheCustomers(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)
	exec(t, conn, "update customers set phone = '905321110009' where id = 1")
	exec(t, conn, "update customers set email = null where id = 1")
	for i, channel := range []string{broker.SMS, broker.Email} {
		c, err := ClaimDelivery(context.Background(), conn, Message{DeliveryID: ids[i], Channel: channel, AttemptNo: 1}, t0)
		if err != nil || c.Outcome != Closed {
			t.Fatalf("%s: the claim is %+v, %v; want closed", channel, c, err)
		}
		r := read(t, conn, ids[i])
		if r.state != Skipped || why(r) != AddressChanged {
			t.Errorf("%s: the row is %s with the last error %q; want skipped with %s", channel, r.state, why(r), AddressChanged)
		}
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

// Consent goes between two attempts. The row waits for its repeat, one call
// is made already, and the claim of the repeat skips it: no second call,
// and the row keeps what the first call left, its count and its mark.
func TestConsentWithdrawnBeforeARepeat(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	fail(t, conn, id, 1, Result{Kind: Unknown, Error: "timeout"})
	exec(t, conn, "update channel_consents set allowed = false where channel = 'sms'")
	due := read(t, conn, id).due
	if c := claim(t, conn, id, 2, due); c.Outcome != Closed {
		t.Fatalf("the claim of the repeat: %+v, want closed", c)
	}
	r := read(t, conn, id)
	if r.state != Skipped || r.attempts != 1 || !r.maybe || why(r) != NoConsent || r.finished == nil || !r.finished.Equal(due) {
		t.Errorf("the row: %+v, last error %q; want skipped, with the one call and its mark kept", r, why(r))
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

// watchedDB hands out transactions that note with what context they are
// rolled back. before, when set, runs right before each rollback.
type watchedDB struct {
	DB
	seen   *rolledBack
	before func()
}

type rolledBack struct {
	called  bool
	limited bool  // the context had a deadline
	over    error // what the context said when the rollback began
}

func (d watchedDB) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := d.DB.Begin(ctx)
	return watchedTx{tx, d}, err
}

type watchedTx struct {
	pgx.Tx
	db watchedDB
}

func (x watchedTx) Rollback(ctx context.Context) error {
	if x.db.before != nil {
		x.db.before()
	}
	_, limited := ctx.Deadline()
	*x.db.seen = rolledBack{called: true, limited: limited, over: ctx.Err()}
	return x.Tx.Rollback(ctx)
}

// The clean-up of a step does not end with the caller's context, and must
// not be without any limit either: a database that has stopped answering
// would hold the worker there.
func TestTheRollbackHasATimeLimitOfItsOwn(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	var seen rolledBack
	// No limit on the caller's side, and a stale message, so that the step
	// ends in its rollback.
	if _, err := ClaimDelivery(context.Background(), watchedDB{DB: conn, seen: &seen}, Message{DeliveryID: id, AttemptNo: 2}, t0); err != nil {
		t.Fatal(err)
	}
	if !seen.called || !seen.limited {
		t.Errorf("the rollback: %+v, want one with a time limit", seen)
	}
}

// A worker that is shutting down gives up in the middle of a step. The
// rollback still has to reach the database: with a context that is over,
// pgx does not roll back, it closes the connection.
func TestTheRollbackRunsWhenTheCallerHasGivenUp(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	ctx, giveUp := context.WithCancel(context.Background())
	defer giveUp()
	var seen rolledBack
	// The caller gives up after the row was read, right before the clean-up.
	db := watchedDB{DB: conn, seen: &seen, before: giveUp}
	if _, err := ClaimDelivery(ctx, db, Message{DeliveryID: id, AttemptNo: 2}, t0); err != nil {
		t.Fatal(err)
	}
	if !seen.called || seen.over != nil {
		t.Errorf("the rollback: %+v, want one with a context that is not over", seen)
	}
	if ctx.Err() == nil {
		t.Fatal("the caller's context was not ended, so the test showed nothing")
	}
	// The connection is still there, and the lock of the row is gone.
	if c := claim(t, conn, id, 1, t0); c.Outcome != Claimed {
		t.Errorf("a claim on the same connection afterwards: %+v", c)
	}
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

// An error ends in a log, and a log is no place for a phone number or an
// e-mail address: an error of Enqueue names the customer.
func TestAnErrorOfEnqueueNamesNoAddress(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The same address twice, which the table does not take.
	twice := []Recipient{
		{CustomerID: 1, Channel: broker.SMS, Address: phone, Body: "hello"},
		{CustomerID: 1, Channel: broker.SMS, Address: phone, Body: "hello"},
	}
	err = Enqueue(ctx, tx, campaign, twice, t0)
	if err == nil {
		t.Fatal("an address was enqueued twice for one campaign")
	}
	if said := err.Error(); strings.Contains(said, phone) || !strings.Contains(said, "customer 1") {
		t.Errorf("the error is %q, want the customer and not the address", said)
	}
}
