package delivery

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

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

// The sweeper counts the calls that were made before. A message that ends its
// worker every time is repeated five times and then ends in the dead letter
// queue, and not never.
func TestTheSixthLeaseThatRunsOut(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	for n := 1; n <= 5; n++ {
		fail(t, conn, id, n, Result{Kind: Retryable, Error: "503"})
	}
	due := read(t, conn, id).due
	if c := claim(t, conn, id, 6, due); c.Outcome != Claimed {
		t.Fatalf("the claim of the sixth call: %s", c.Outcome)
	}
	if n, err := SweepLeases(context.Background(), conn, due.Add(Lease+time.Second), steady); err != nil || n != 1 {
		t.Fatalf("the sweep ended %d attempts, %v; want 1", n, err)
	}
	if r := read(t, conn, id); r.state != Dead || r.attempts != 6 || !r.maybe || r.finished == nil {
		t.Errorf("the row after the sweep: %+v, want a dead one after six calls", r)
	}
	letters := outbox(t, conn, id)
	if last := letters[len(letters)-1]; last.exchange != broker.DeadLetterExchange || last.message.Attempts != 6 {
		t.Errorf("the last message: %+v, want one for the dead letter queue", last)
	}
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
	// Every call was refused for certain, so nobody has the message.
	if r := read(t, conn, ids[0]); r.state != Dead || r.maybe {
		t.Fatalf("the SMS is %s, and may have arrived: %v; want a dead one that did not", r.state, r.maybe)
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
