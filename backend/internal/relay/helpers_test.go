package relay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// These tests run against a real RabbitMQ and a real PostgreSQL, the ones
// `make test` starts. Each test has a virtual host and a database of its own.

// promptly is how long a test waits for a message that has to come. It is
// long because it only ends a test that fails: a broker on a busy disk once
// took more than a second. That a message does not come too early is checked
// by itself.
const promptly = 10 * time.Second

const (
	phone = "905321110001"
	mail  = "one@example.com"
)

// bench is a migrated database with one customer who can be reached on both
// channels, and a virtual host with the queues of the project.
type bench struct {
	t     *testing.T
	db    *pgx.Conn
	url   string // of the database
	vhost string // the URL of the virtual host
	conn  *amqp.Connection
	ch    *amqp.Channel // for what the test itself declares and reads
	relay *relay.Relay
}

func start(t *testing.T, batch int, wait time.Duration) *bench {
	t.Helper()
	ctx := context.Background()
	b := &bench{t: t, url: testdb.New(t)}
	b.db = testdb.Connect(t, b.url)
	if err := store.Migrate(ctx, b.db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	b.exec("insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email) values (1, 'Test', '1990-01-01', 'tr', 'standard', $1, $2)", phone, mail)
	b.exec("insert into channel_consents (channel, address, allowed) values ('sms', $1, true), ('email', $2, true)", phone, mail)

	b.vhost = testbroker.New(t)
	b.conn = testbroker.Dial(t, b.vhost)
	b.ch = b.channel()
	if err := broker.Declare(b.ch); err != nil {
		t.Fatalf("declare the topology: %v", err)
	}
	b.relay = b.newRelay(batch, wait)
	return b
}

func (b *bench) channel() *amqp.Channel {
	b.t.Helper()
	ch, err := b.conn.Channel()
	if err != nil {
		b.t.Fatalf("open an AMQP channel: %v", err)
	}
	return ch
}

// newRelay returns a relay on the connection of the bench.
func (b *bench) newRelay(batch int, wait time.Duration) *relay.Relay {
	b.t.Helper()
	r, err := relay.New(b.conn, batch, wait)
	if err != nil {
		b.t.Fatal(err)
	}
	return r
}

func (b *bench) exec(sql string, args ...any) {
	b.t.Helper()
	if _, err := b.db.Exec(context.Background(), sql, args...); err != nil {
		b.t.Fatalf("%s: %v", sql, err)
	}
}

// approve makes a campaign and enqueues it for the customer's two addresses.
// It returns the ids of the SMS and of the e-mail. Two rows of the outbox
// come with them, the SMS first.
func (b *bench) approve() (sms, email string) {
	b.t.Helper()
	ctx := context.Background()
	var campaign int64
	if err := b.db.QueryRow(ctx, "insert into campaigns (brief, status) values ('brief', 'draft') returning id").Scan(&campaign); err != nil {
		b.t.Fatal(err)
	}
	tx, err := b.db.Begin(ctx)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	recipients := []delivery.Recipient{
		{CustomerID: 1, Channel: broker.SMS, Address: phone, Body: "hello"},
		{CustomerID: 1, Channel: broker.Email, Address: mail, Subject: "Offer", Body: "hello"},
	}
	if err := delivery.Enqueue(ctx, tx, campaign, recipients, time.Now()); err != nil {
		b.t.Fatalf("enqueue: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		b.t.Fatal(err)
	}
	for channel, id := range map[string]*string{broker.SMS: &sms, broker.Email: &email} {
		if err := b.db.QueryRow(ctx, "select id::text from deliveries where campaign_id = $1 and channel = $2", campaign, channel).Scan(id); err != nil {
			b.t.Fatal(err)
		}
	}
	return sms, email
}

// once runs one round and fails the test when the round fails.
func (b *bench) once(r *relay.Relay) relay.Round {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	round, err := r.Once(ctx, b.db)
	if err != nil {
		b.t.Fatalf("a round of the relay: %v", err)
	}
	return round
}

// unpublished returns the ids of the rows the relay has not marked, oldest
// first.
func (b *bench) unpublished() []int64 {
	b.t.Helper()
	rows, err := b.db.Query(context.Background(), "select id from outbox where published_at is null order by id")
	if err != nil {
		b.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		b.t.Fatal(err)
	}
	return ids
}

func (b *bench) consume(queue string) <-chan amqp.Delivery {
	b.t.Helper()
	deliveries, err := b.ch.Consume(queue, "", false, false, false, false, nil)
	if err != nil {
		b.t.Fatalf("consume from %s: %v", queue, err)
	}
	return deliveries
}

// next waits for a message, acknowledges it and returns it with what it asks
// for.
func (b *bench) next(deliveries <-chan amqp.Delivery, within time.Duration) (amqp.Delivery, delivery.Message) {
	b.t.Helper()
	select {
	case d, open := <-deliveries:
		if !open {
			b.t.Fatal("the consumer was closed")
		}
		if err := d.Ack(false); err != nil {
			b.t.Fatalf("acknowledge: %v", err)
		}
		var m delivery.Message
		if err := json.Unmarshal(d.Body, &m); err != nil {
			b.t.Fatalf("the message %q is not what a worker reads: %v", d.Body, err)
		}
		return d, m
	case <-time.After(within):
		b.t.Fatalf("no message within %v", within)
	}
	return amqp.Delivery{}, delivery.Message{}
}

func (b *bench) nothing(deliveries <-chan amqp.Delivery, what string) {
	b.t.Helper()
	select {
	case d := <-deliveries:
		b.t.Errorf("%s: a message arrived, %q", what, d.Body)
	case <-time.After(300 * time.Millisecond):
	}
}

// recorder keeps what the relay logs.
type recorder struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.Write(p)
}

func (r *recorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

func (r *recorder) logger() *slog.Logger { return slog.New(slog.NewTextHandler(r, nil)) }

// eventually waits until a condition holds.
func eventually(t *testing.T, within time.Duration, what string, holds func() bool) {
	t.Helper()
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if holds() {
			return
		}
	}
	t.Fatalf("%s: not within %v", what, within)
}

// run starts Run on a pool of its own and returns what it ends with.
func (b *bench) run(ctx context.Context, r *relay.Relay, idle time.Duration, log *slog.Logger) <-chan error {
	b.t.Helper()
	pool, err := pgxpool.New(context.Background(), b.url)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(pool.Close)
	return b.runOn(ctx, r, pool, idle, log)
}

func (b *bench) runOn(ctx context.Context, r *relay.Relay, db relay.DB, idle time.Duration, log *slog.Logger) <-chan error {
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx, db, idle, log) }()
	return done
}

func ended(t *testing.T, done <-chan error, within time.Duration) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(within):
		t.Fatalf("the relay did not end within %v", within)
	}
	return nil
}

var quiet = slog.New(slog.DiscardHandler)

const short = 20 * time.Millisecond
