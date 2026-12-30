package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/sender"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

const (
	phone = "905321110001"
	mail  = "one@example.com"
)

// provider is the provider of a test. It answers a call with the next answer
// that was set for the delivery, and accepts when none is left.
type provider struct {
	mu      sync.Mutex
	calls   []call
	answers map[string][]delivery.Result
	// hold, when it is set, keeps every call until it is closed.
	hold chan struct{}
	// entered gets a value when a call has arrived.
	entered chan string
}

type call struct {
	id string
	m  sender.Message
	at time.Time
}

func (p *provider) Send(_ context.Context, id string, m sender.Message) delivery.Result {
	p.mu.Lock()
	p.calls = append(p.calls, call{id, m, time.Now()})
	answer := delivery.Result{Kind: delivery.Accepted}
	if left := p.answers[id]; len(left) > 0 {
		answer, p.answers[id] = left[0], left[1:]
	}
	hold := p.hold
	p.mu.Unlock()
	select {
	case p.entered <- id:
	default:
	}
	if hold != nil {
		<-hold
	}
	return answer
}

// answer sets what the next calls for a delivery get.
func (p *provider) answer(id string, results ...delivery.Result) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answers[id] = append(p.answers[id], results...)
}

// got returns the calls for a delivery, oldest first.
func (p *provider) got(id string) []call {
	p.mu.Lock()
	defer p.mu.Unlock()
	var calls []call
	for _, c := range p.calls {
		if c.id == id {
			calls = append(calls, c)
		}
	}
	return calls
}

func (p *provider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

// recorder keeps what the worker logs.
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

// bench is a migrated database with one customer who can be reached on both
// channels, a virtual host with the queues of the project, and a provider.
type bench struct {
	t        *testing.T
	db       *pgxpool.Pool
	vhost    string
	conn     *amqp.Connection
	ch       *amqp.Channel // for what the test itself publishes and reads
	relay    *relay.Relay
	provider *provider
	log      *recorder
	// ahead is how far the clock of the worker is ahead of the real one. A
	// test moves it to let a lease run out.
	ahead atomic.Int64
}

func start(t *testing.T) *bench {
	t.Helper()
	ctx := context.Background()
	url := testdb.New(t)
	if err := store.Migrate(ctx, testdb.Connect(t, url)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	b := &bench{t: t, db: pool, log: &recorder{}}
	b.provider = &provider{answers: map[string][]delivery.Result{}, entered: make(chan string, 100)}
	b.exec("insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email) values (1, 'Test', '1990-01-01', 'tr', 'standard', $1, $2)", phone, mail)
	b.exec("insert into channel_consents (channel, address, allowed) values ('sms', $1, true), ('email', $2, true)", phone, mail)

	b.vhost = testbroker.New(t)
	b.conn = testbroker.Dial(t, b.vhost)
	if b.ch, err = b.conn.Channel(); err != nil {
		t.Fatal(err)
	}
	if err := broker.Declare(b.ch); err != nil {
		t.Fatalf("declare the topology: %v", err)
	}
	if err := b.ch.Confirm(false); err != nil {
		t.Fatal(err)
	}
	if b.relay, err = relay.New(b.conn, relay.Batch, relay.ConfirmWait); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *bench) exec(sql string, args ...any) {
	b.t.Helper()
	if _, err := b.db.Exec(context.Background(), sql, args...); err != nil {
		b.t.Fatalf("%s: %v", sql, err)
	}
}

// approve makes a campaign and enqueues it for the customer's two addresses.
// It returns the ids of the SMS and of the e-mail. Their messages are in the
// outbox, not in a queue yet.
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

// flush publishes what is in the outbox.
func (b *bench) flush() {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		round, err := b.relay.Once(ctx, b.db)
		if err != nil {
			b.t.Fatalf("publish the outbox: %v", err)
		}
		if round.Taken == 0 {
			return
		}
	}
}

// publish puts a message into a queue as the test wrote it, past the outbox.
func (b *bench) publish(queue string, body any) {
	b.t.Helper()
	raw, isText := body.(string)
	if !isText {
		encoded, err := json.Marshal(body)
		if err != nil {
			b.t.Fatal(err)
		}
		raw = string(encoded)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	confirmation, err := b.ch.PublishWithDeferredConfirmWithContext(ctx, broker.Exchange, queue, true, false, amqp.Publishing{DeliveryMode: amqp.Persistent, Body: []byte(raw)})
	if err != nil {
		b.t.Fatal(err)
	}
	if acked, err := confirmation.WaitContext(ctx); err != nil || !acked {
		b.t.Fatalf("publish to %s: confirmed %v, %v", queue, acked, err)
	}
}

// ready returns how many messages of a queue wait for a consumer.
func (b *bench) ready(queue string) int {
	b.t.Helper()
	ch, err := b.conn.Channel()
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = ch.Close() }()
	q, err := ch.QueueDeclarePassive(queue, true, false, false, false, nil)
	if err != nil {
		b.t.Fatalf("look at %s: %v", queue, err)
	}
	return q.Messages
}

// reading waits until the worker reads all four queues. A message that is
// taken says only that the first of them is read: the worker opens them one
// after the other, and a connection that is lost meanwhile is another error.
func (b *bench) reading() {
	b.t.Helper()
	eventually(b.t, 10*time.Second, "all four queues are read", func() bool {
		for _, channel := range []string{broker.SMS, broker.Email} {
			for _, queue := range []string{broker.SendQueue(channel), broker.RetryQueue(channel)} {
				q, err := b.ch.QueueDeclarePassive(queue, true, false, false, false, nil)
				if err != nil {
					b.t.Fatalf("look at %s: %v", queue, err)
				}
				if q.Consumers == 0 {
					return false
				}
			}
		}
		return true
	})
}

// empty says that no message of a queue waits for a consumer, a moment
// after the worker has gone: a message that it puts back, or loses with its
// channel, is in the queue again some thousandths of a second later.
func (b *bench) empty(queue string) bool {
	b.t.Helper()
	time.Sleep(300 * time.Millisecond)
	return b.ready(queue) == 0
}

// waiting puts a message into a queue whose channel is paused for an hour, so
// that a handler of the worker holds it and waits. It returns the id.
func (b *bench) waiting(queue, channel string) string {
	b.t.Helper()
	sms, email := b.approve()
	id := map[string]string{broker.SMS: sms, broker.Email: email}[channel]
	if err := delivery.PauseChannel(context.Background(), b.db, channel, time.Now().Add(time.Hour)); err != nil {
		b.t.Fatal(err)
	}
	b.publish(queue, delivery.Message{DeliveryID: id, Channel: channel, AttemptNo: 1})
	return id
}

// direct approves n campaigns and puts the message of each SMS into the
// given queue, past the outbox. The e-mails stay where they are.
func (b *bench) direct(queue string, n int) []string {
	b.t.Helper()
	var ids []string
	for range n {
		sms, _ := b.approve()
		ids = append(ids, sms)
	}
	b.exec("delete from outbox")
	for _, id := range ids {
		b.publish(queue, delivery.Message{DeliveryID: id, Channel: broker.SMS, AttemptNo: 1})
	}
	return ids
}

type row struct {
	state     string
	attempts  int
	attemptNo int
	maybe     bool
	due       time.Time
	lastError string
}

func (b *bench) row(id string) row {
	b.t.Helper()
	var r row
	err := b.db.QueryRow(context.Background(),
		"select state, attempts, attempt_no, maybe_delivered, next_attempt_at, coalesce(last_error, '') from deliveries where id = $1", id).
		Scan(&r.state, &r.attempts, &r.attemptNo, &r.maybe, &r.due, &r.lastError)
	if err != nil {
		b.t.Fatal(err)
	}
	return r
}

// until waits for a row to reach a state.
func (b *bench) until(id, state string) row {
	b.t.Helper()
	var r row
	eventually(b.t, 10*time.Second, "delivery "+id+" is "+state, func() bool {
		r = b.row(id)
		return r.state == state
	})
	return r
}

func eventually(t *testing.T, within time.Duration, what string, holds func() bool) {
	t.Helper()
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if holds() {
			return
		}
	}
	t.Fatalf("%s: not within %v", what, within)
}

// quick is a worker that does not wait where a test does not ask for it: no
// hold at the start, a high rate, short pauses, and a repeat after a tenth of
// a second.
func quick() Config {
	cfg := DefaultConfig()
	cfg.SendRate, cfg.RetryRate = 1000, 1000
	cfg.SendHandlers, cfg.RetryHandlers = 4, 2
	cfg.Hold = 0
	cfg.Pause = 50 * time.Millisecond
	cfg.Backoff = delivery.Backoff{Unit: 100 * time.Millisecond, Random: func() float64 { return 0 }}
	return cfg
}

// running is a worker that runs.
type running struct {
	t       *testing.T
	w       *Worker
	conn    *amqp.Connection
	cancel  context.CancelFunc
	done    chan error
	started time.Time
}

// run starts a worker on a connection of its own and on the given database.
func (b *bench) run(cfg Config, db DB) *running {
	b.t.Helper()
	conn, err := broker.Dial(b.vhost)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = conn.Close() })
	if db == nil {
		db = b.db
	}
	w, err := New(conn, db, b.provider, cfg, slog.New(slog.NewTextHandler(b.log, nil)))
	if err != nil {
		b.t.Fatal(err)
	}
	w.now = func() time.Time { return time.Now().Add(time.Duration(b.ahead.Load())) }
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{t: b.t, w: w, conn: conn, cancel: cancel, done: make(chan error, 1), started: time.Now()}
	go func() { r.done <- w.Run(ctx) }()
	b.t.Cleanup(func() {
		// The worker is gone before the test ends, and with it its use of
		// the database and of the virtual host, which are removed next.
		cancel()
		select {
		case err := <-r.done:
			r.done <- err
		case <-time.After(15 * time.Second):
		}
	})
	return r
}

// stop tells the worker to stop and returns what Run ended with.
func (r *running) stop() error {
	r.t.Helper()
	r.cancel()
	return r.ended(15 * time.Second)
}

func (r *running) ended(within time.Duration) error {
	r.t.Helper()
	select {
	case err := <-r.done:
		r.done <- err
		return err
	case <-time.After(within):
		r.t.Fatalf("the worker did not end within %v", within)
	}
	return nil
}
