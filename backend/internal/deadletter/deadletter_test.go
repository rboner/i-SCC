package deadletter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

type bench struct {
	t    *testing.T
	db   *pgx.Conn
	conn *amqp.Connection
	ch   *amqp.Channel
}

func start(t *testing.T) *bench {
	t.Helper()
	b := &bench{t: t, db: testdb.Connect(t, testdb.New(t))}
	if err := store.Migrate(context.Background(), b.db); err != nil {
		t.Fatal(err)
	}
	b.conn = testbroker.Dial(t, testbroker.New(t))
	var err error
	if b.ch, err = b.conn.Channel(); err != nil {
		t.Fatal(err)
	}
	if err := broker.Declare(b.ch); err != nil {
		t.Fatal(err)
	}
	if err := b.ch.Confirm(false); err != nil {
		t.Fatal(err)
	}
	return b
}

// dead writes n rows that are dead at their sixth attempt.
func (b *bench) dead(n int) []string {
	b.t.Helper()
	ctx := context.Background()
	rows, err := b.db.Query(ctx,
		`with c as (insert into campaigns (brief, status) values ('brief', 'completed') returning id),
		      p as (insert into customers (id, last_name, birth_date, language, loyalty_tier, phone)
		            select c.id * 1000 + g, 'Test', '1990-01-01', 'tr', 'standard', (905320000000 + c.id * 1000 + g)::text from c, generate_series(1, $1) g returning id, phone)
		 insert into deliveries (campaign_id, customer_id, channel, address, body, state, attempts, attempt_no, next_attempt_at, finished_at)
		 select c.id, p.id, 'sms', p.phone, 'hello', 'dead', 6, 6, now(), now() from c, p returning id::text`, n)
	if err != nil {
		b.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		b.t.Fatal(err)
	}
	return ids
}

func (b *bench) put(body string) {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	confirmation, err := b.ch.PublishWithDeferredConfirmWithContext(ctx, broker.DeadLetterExchange, broker.DeadLetterQueue(broker.SMS), true, false, amqp.Publishing{DeliveryMode: amqp.Persistent, Body: []byte(body)})
	if err != nil {
		b.t.Fatal(err)
	}
	if acked, err := confirmation.WaitContext(ctx); err != nil || !acked {
		b.t.Fatalf("confirmed %v, %v", acked, err)
	}
}

func letterFor(id string, attempt int) string {
	encoded, err := json.Marshal(map[string]any{"delivery_id": id, "channel": "sms", "attempt_no": attempt, "attempts": 6, "last_error": "503"})
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

// depth waits until the queue has n messages that a consumer could get.
func (b *bench) depth(n int) {
	b.t.Helper()
	got := -1
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		q, err := b.ch.QueueDeclarePassive(broker.DeadLetterQueue(broker.SMS), true, false, false, false, nil)
		if err != nil {
			b.t.Fatal(err)
		}
		if got = q.Messages; got == n {
			return
		}
	}
	b.t.Errorf("%d messages are in the dead letter queue, want %d", got, n)
}

var silent = slog.New(slog.DiscardHandler)

// The queue has messages of every kind. Those whose rows are dead stay, all
// of them and as they were, and every other one goes.
func TestClear(t *testing.T) {
	ctx := context.Background()
	b := start(t)
	theirs, ours := b.dead(5), b.dead(3)
	for i := range theirs {
		b.put(letterFor(theirs[i], 6))
		if i < len(ours) {
			b.put(letterFor(ours[i], 6))
		}
	}
	b.put(letterFor(theirs[0], 5))                                   // of an attempt before a redrive
	b.put(letterFor("00000000-0000-4000-8000-000000000000", 1))      // its row is gone
	b.put("{")                                                       // cannot be read
	b.put(fmt.Sprintf(`{"delivery_id":%q,"attempt_no":6}`, ours[0])) // a copy that the broker made, with its first fields only
	if _, err := b.db.Exec(ctx, "update deliveries set state = 'queued', attempts = 0, attempt_no = 7, finished_at = null where id = any($1)", ours); err != nil {
		t.Fatal(err)
	}
	b.depth(12)

	var log strings.Builder
	done, err := Clear(ctx, b.conn, b.db, broker.SMS, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil || done != (Cleared{Dropped: 7, Kept: 5}) {
		t.Errorf("%+v, %v; want 7 dropped and 5 kept", done, err)
	}
	if !strings.Contains(log.String(), "cannot be read") || strings.Contains(log.String(), "{\"") {
		t.Errorf("the log: %q", log.String())
	}
	b.depth(5)
	left := map[string]bool{}
	for {
		d, found, err := b.ch.Get(broker.DeadLetterQueue(broker.SMS), true)
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			break
		}
		var m delivery.Message
		if err := json.Unmarshal(d.Body, &m); err != nil {
			t.Fatal(err)
		}
		left[m.DeliveryID] = true
	}
	for _, id := range theirs {
		if !left[id] {
			t.Errorf("the message of %s is gone, and its row is still dead", id)
		}
	}
}

func TestClearAnEmptyQueue(t *testing.T) {
	b := start(t)
	if done, err := Clear(context.Background(), b.conn, b.db, broker.SMS, silent); err != nil || done != (Cleared{}) {
		t.Errorf("%+v, %v", done, err)
	}
}

// Letters that cannot be read ask the database nothing, and end with the
// command all the same.
func TestAClearingThatIsStoppedDropsNothingMore(t *testing.T) {
	b := start(t)
	b.put("{")
	b.depth(1)
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if done, err := Clear(ctx, b.conn, b.db, broker.SMS, silent); !errors.Is(err, context.Canceled) || done != (Cleared{}) {
		t.Errorf("%+v, %v; want nothing dropped", done, err)
	}
	b.depth(1)
}

// broken is a database that is lost after some looks.
type broken struct {
	delivery.Reader
	left int
}

type noRow struct{}

func (noRow) Scan(...any) error { return errors.New("the database is lost") }

func (b *broken) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if b.left--; b.left < 0 {
		return noRow{}
	}
	return b.Reader.QueryRow(ctx, sql, args...)
}

// The database is lost in the middle. No message is dropped that nobody
// looked at, and none is held back: the next run finds them.
func TestClearWithoutADatabase(t *testing.T) {
	b := start(t)
	ids := b.dead(4)
	for _, id := range ids {
		b.put(letterFor(id, 6))
	}
	b.put(letterFor(ids[0], 5))
	b.depth(5)
	if _, err := Clear(context.Background(), b.conn, &broken{b.db, 2}, broker.SMS, silent); err == nil {
		t.Error("no error without a database")
	}
	b.depth(5)
	if done, err := Clear(context.Background(), b.conn, b.db, broker.SMS, silent); err != nil || done != (Cleared{Dropped: 1, Kept: 4}) {
		t.Errorf("the next run: %+v, %v", done, err)
	}
	b.depth(4)

	over, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Clear(over, b.conn, b.db, broker.SMS, silent); !errors.Is(err, context.Canceled) {
		t.Errorf("a run whose time is over: %v", err)
	}
	b.depth(4)
}
