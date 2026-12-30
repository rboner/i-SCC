package delivery

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// useUp fails the calls that a row has left, so that it is dead.
func useUp(t *testing.T, conn *pgx.Conn, id string, r Result) {
	t.Helper()
	first := read(t, conn, id).attemptNo
	for n := first; n < first+MaxCalls; n++ {
		fail(t, conn, id, n, r)
	}
	if got := read(t, conn, id).state; got != Dead {
		t.Fatalf("the row is %s after %d calls, want dead", got, MaxCalls)
	}
}

func redriven(t *testing.T, db DB, campaign int64, at time.Time) map[string]int {
	t.Helper()
	back, err := Redrive(context.Background(), db, campaign, at)
	if err != nil {
		t.Fatal(err)
	}
	return back
}

// A dead row starts again: its six calls, a new number for its attempt and a
// message for the send queue. What is known about it stays: the key, that it
// may have arrived, and the last error. The campaign is open again.
func TestARedrive(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)
	useUp(t, conn, ids[0], Result{Kind: Unknown, Error: "no answer"})
	// The e-mail is sent, and a redrive leaves it alone.
	c, err := ClaimDelivery(ctx, conn, Message{DeliveryID: ids[1], Channel: broker.Email, AttemptNo: 1}, t0)
	if err != nil || c.Outcome != Claimed {
		t.Fatal(c.Outcome, err)
	}
	finish(t, conn, ids[1], c.Token, Result{Kind: Accepted}, t0)
	if n, err := CompleteCampaigns(ctx, conn); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	// Another campaign has a dead row of its own.
	other := newCampaign(t, conn)
	theirs := enqueue(t, conn, other, toPhone)[0]
	useUp(t, conn, theirs, Result{Kind: Retryable, Error: "503"})

	before, letters := read(t, conn, ids[0]), len(outbox(t, conn, ids[0]))
	at := t0.Add(time.Hour)
	if back := redriven(t, conn, campaign, at); !maps.Equal(back, map[string]int{broker.SMS: 1}) {
		t.Errorf("%v were put back, want one SMS", back)
	}
	r := read(t, conn, ids[0])
	if r.state != Queued || r.attempts != 0 || r.attemptNo != before.attemptNo+1 || !r.maybe || !r.due.Equal(at) || r.finished != nil || r.token != nil || why(r) != "no answer" {
		t.Errorf("the row is %+v", r)
	}
	if got := outbox(t, conn, ids[0]); len(got) != letters+1 || got[letters].exchange != broker.Exchange || got[letters].routingKey != broker.SendQueue(broker.SMS) || got[letters].deliverAt != nil ||
		got[letters].message.Message != (Message{DeliveryID: ids[0], Channel: broker.SMS, AttemptNo: r.attemptNo}) {
		t.Errorf("the messages of the row: %+v", got)
	}
	if got := status(t, conn, campaign); got != "sending" {
		t.Errorf("the campaign is %s, want sending again", got)
	}
	if got := read(t, conn, ids[1]); got.state != Sent || got.attemptNo != 1 {
		t.Errorf("the row that was sent is %+v", got)
	}
	if got := read(t, conn, theirs).state; got != Dead {
		t.Errorf("the row of another campaign is %s", got)
	}

	// The message of the attempt before is stale, and the new one is taken.
	if c := claim(t, conn, ids[0], before.attemptNo, at); c.Outcome != Stale {
		t.Errorf("the message from before the redrive: %s", c.Outcome)
	}
	// Six more calls, and dead again.
	useUp(t, conn, ids[0], Result{Kind: Retryable, Error: "503"})
	if got := read(t, conn, ids[0]); got.attempts != MaxCalls || got.attemptNo != 2*MaxCalls || !got.maybe {
		t.Errorf("after six more calls the row is %+v", got)
	}
}

// Nothing is dead: nothing changes, and a completed campaign stays so.
func TestARedriveOfNothing(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	finish(t, conn, id, claim(t, conn, id, 1, t0).Token, Result{Kind: Permanent, Error: "400"}, t0)
	if _, err := CompleteCampaigns(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if back := redriven(t, conn, campaign, t0); len(back) != 0 {
		t.Errorf("%v were put back", back)
	}
	if got := status(t, conn, campaign); got != "completed" || read(t, conn, id).state != Failed || len(outbox(t, conn, id)) != 1 {
		t.Errorf("the campaign is %s, the row %+v", got, read(t, conn, id))
	}
	if _, err := Redrive(ctx, conn, 999, t0); !errors.Is(err, ErrNoCampaign) {
		t.Errorf("a campaign that does not exist: %v", err)
	}
	if _, err := Republish(ctx, conn, 999, time.Minute, t0); !errors.Is(err, ErrNoCampaign) {
		t.Errorf("a campaign that does not exist: %v", err)
	}
}

// The message for the dead letter queue has not left the outbox yet when its
// row is put back. It is held back: it would lie there for a row that lives.
func TestARedriveHoldsBackTheDeadLetter(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	useUp(t, conn, id, Result{Kind: Retryable, Error: "503"})
	exec(t, conn, "update outbox set published_at = now() where exchange <> $1", broker.DeadLetterExchange)
	redriven(t, conn, campaign, t0)
	rows, err := conn.Query(ctx, "select routing_key from outbox where published_at is null")
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(waiting) != 1 || waiting[0] != broker.SendQueue(broker.SMS) {
		t.Errorf("the messages that wait are for %v, %v; want the send queue alone", waiting, err)
	}
}

// A completion check that runs at the same moment waits for the redrive, and
// then sees the open row.
func TestACampaignIsNotCompletedDuringARedrive(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	useUp(t, conn, id, Result{Kind: Retryable, Error: "503"})
	whileHeld(t, conn,
		func(tx pgx.Tx) { redriven(t, tx, campaign, t0) },
		func(ctx context.Context, db DB) {
			if n, err := CompleteCampaigns(ctx, db); err != nil || n != 0 {
				t.Errorf("the check completed %d campaigns, %v; want none", n, err)
			}
		})
	if got := status(t, conn, campaign); got != "sending" {
		t.Errorf("the campaign is %s, although a row is queued again", got)
	}
}

// Messages that the broker lost are asked for again, for the same attempt:
// each row that is overdue, in the queue it belongs to, and no other row.
func TestOverdueRowsAreAskedForAgain(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	exec(t, conn, "insert into customers (id, last_name, birth_date, language, loyalty_tier, phone) select n, 'Test', '1990-01-01', 'tr', 'standard', '90532111100' || n from generate_series(2, 6) n")
	exec(t, conn, "insert into channel_consents (channel, address, allowed) select 'sms', phone, true from customers where id > 1")
	to := func(n int64) Recipient {
		return Recipient{CustomerID: n, Channel: broker.SMS, Address: "90532111100" + string(rune('0'+n)), Body: "hello"}
	}
	ids := enqueue(t, conn, campaign, toMail, toPhone, to(2), to(3), to(4), to(5), to(6))
	queued, waits, claimed, sent, dead, inOutbox := ids[0], ids[1], ids[2], ids[3], ids[4], ids[5]
	fresh := ids[6]
	fail(t, conn, waits, 1, Result{Kind: Retryable, Error: "503"})
	claim(t, conn, claimed, 1, t0)
	finish(t, conn, sent, claim(t, conn, sent, 1, t0).Token, Result{Kind: Accepted}, t0)
	useUp(t, conn, dead, Result{Kind: Retryable, Error: "503"})
	exec(t, conn, "update outbox set published_at = now() where delivery_id <> $1", inOutbox)
	at := t0.Add(10 * time.Minute)
	exec(t, conn, "update deliveries set next_attempt_at = $2 where id = $1", fresh, at.Add(-5*time.Minute))
	// Another campaign is overdue too, and is not asked about.
	theirs := enqueue(t, conn, newCampaign(t, conn), toPhone)[0]
	exec(t, conn, "update outbox set published_at = now() where delivery_id = $1", theirs)

	before := map[string]int{}
	for _, id := range append(ids, theirs) {
		before[id] = len(outbox(t, conn, id))
	}
	asked, err := Republish(ctx, conn, campaign, 5*time.Minute, at)
	if err != nil || !maps.Equal(asked, map[string]int{broker.SMS: 1, broker.Email: 1}) {
		t.Fatalf("%v, %v; want the two rows that wait", asked, err)
	}
	for id, want := range map[string]string{queued: broker.SendQueue(broker.Email), waits: broker.RetryQueue(broker.SMS), claimed: "", sent: "", dead: "", inOutbox: "", fresh: "", theirs: ""} {
		got := outbox(t, conn, id)
		if want == "" {
			if len(got) != before[id] {
				t.Errorf("a row that is %s was asked for: %+v", read(t, conn, id).state, got)
			}
			continue
		}
		last, r := got[len(got)-1], read(t, conn, id)
		if len(got) != before[id]+1 || last.exchange != broker.Exchange || last.routingKey != want || last.deliverAt != nil || last.message.AttemptNo != r.attemptNo {
			t.Errorf("the messages of a row in %s: %+v", r.state, got)
		}
	}
	// Asked twice, the second time there is nothing to ask for: the messages
	// of the first still wait in the outbox.
	if asked, err := Republish(ctx, conn, campaign, 5*time.Minute, at); err != nil || len(asked) != 0 {
		t.Errorf("a second time: %v, %v", asked, err)
	}
}

// A dead letter says something only while its row is dead with the attempt
// that it names.
func TestWhetherADeadLetterStillStands(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)
	useUp(t, conn, ids[0], Result{Kind: Retryable, Error: "503"})
	for what, c := range map[string]struct {
		m    Message
		want bool
	}{
		"its row is dead":          {Message{DeliveryID: ids[0], AttemptNo: MaxCalls}, true},
		"another attempt":          {Message{DeliveryID: ids[0], AttemptNo: MaxCalls - 1}, false},
		"its row is open":          {Message{DeliveryID: ids[1], AttemptNo: 1}, false},
		"there is no such row":     {Message{DeliveryID: "00000000-0000-4000-8000-000000000000", AttemptNo: 1}, false},
		"a number no row can have": {Message{DeliveryID: ids[0], AttemptNo: 3_000_000_000}, false},
		"that is no id of a row":   {Message{DeliveryID: "x", AttemptNo: 1}, false},
	} {
		if got, err := StillDead(ctx, conn, c.m); err != nil || got != c.want {
			t.Errorf("%s: %v, %v; want %v", what, got, err, c.want)
		}
	}
}
