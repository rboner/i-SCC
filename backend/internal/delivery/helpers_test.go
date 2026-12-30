package delivery

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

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

// why returns the last error of a row, or nothing when it has none.
func why(r row) string {
	if r.lastError == nil {
		return ""
	}
	return *r.lastError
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

func status(t *testing.T, conn *pgx.Conn, campaign int64) string {
	t.Helper()
	var s string
	if err := conn.QueryRow(context.Background(), "select status from campaigns where id = $1", campaign).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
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
