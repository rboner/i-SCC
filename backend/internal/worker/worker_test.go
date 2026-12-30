package worker

// These tests run a worker against a real RabbitMQ and a real PostgreSQL, the
// ones `make test` starts, with a provider that the test plays itself. Each
// test has a virtual host and a database of its own.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/deadletter"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	mock "github.com/rboner/i-SCC/backend/internal/provider"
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

// The six steps for a message of each channel: the call carries the id of the
// delivery and what the row holds, the row is sent, and the message is
// acknowledged, which shows in a queue that stays empty when the worker is
// gone.
func TestAMessageGoesThroughTheSixSteps(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	b.flush()
	w := b.run(quick(), nil)
	for id, want := range map[string]sender.Message{
		sms:   {Channel: broker.SMS, Address: phone, Text: "hello"},
		email: {Channel: broker.Email, Address: mail, Subject: "Offer", Text: "hello"},
	} {
		if r := b.until(id, delivery.Sent); r.attempts != 1 || r.attemptNo != 1 || r.maybe || r.lastError != "" {
			t.Errorf("%s: the row is %+v", want.Channel, r)
		}
		calls := b.provider.got(id)
		if len(calls) != 1 || calls[0].m != want {
			t.Errorf("%s: the calls are %+v, want one with %+v", want.Channel, calls, want)
		}
	}
	if err := w.stop(); err != nil {
		t.Errorf("the worker ended with %v", err)
	}
	for _, queue := range []string{broker.SendQueue(broker.SMS), broker.SendQueue(broker.Email)} {
		if !b.empty(queue) {
			t.Errorf("a message is back in %s: a message that was handled was not acknowledged", queue)
		}
	}
	if said := b.log.String(); said != "" {
		t.Errorf("a run without a fault logged %q", said)
	}
}

// A stale message is dropped, and it takes no turn at the rate limit: with
// one call every five seconds, the message behind four stale ones would
// otherwise wait twenty. A message whose row does not exist is stale too,
// and gets a line in the log.
func TestAStaleMessageTakesNoTurn(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	queue := broker.SendQueue(broker.SMS)
	b.publish(queue, delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 2})
	b.publish(queue, delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 7})
	b.publish(queue, delivery.Message{DeliveryID: "00000000-0000-4000-8000-000000000000", Channel: broker.SMS, AttemptNo: 1})
	b.publish(queue, "{}")
	b.flush() // the message of the approval comes last

	cfg := quick()
	cfg.SendRate, cfg.SendHandlers = 0.2, 1
	w := b.run(cfg, nil)
	eventually(t, 4*time.Second, "the message behind the stale ones is sent", func() bool { return b.row(sms).state == delivery.Sent })
	if calls := b.provider.got(sms); len(calls) != 1 || b.provider.count() > 2 { // the SMS, and the e-mail of the approval
		t.Errorf("the provider got %d calls for the SMS and %d in all, want one for each row", len(calls), b.provider.count())
	}
	if said := b.log.String(); strings.Count(said, "a message for a delivery that does not exist is dropped") != 2 {
		t.Errorf("the log has not one line for each of the two messages without a row: %q", said)
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if !b.empty(queue) {
		t.Errorf("a message is back in %s: a stale message was not acknowledged", queue)
	}
}

// beforeClaim is a database in which something happens right before the first
// transaction that a worker opens, which is its claim.
type beforeClaim struct {
	DB
	once sync.Once
	do   func()
}

func (b *beforeClaim) Begin(ctx context.Context) (pgx.Tx, error) {
	b.once.Do(b.do)
	return b.DB.Begin(ctx)
}

// The row is taken between the look at it and the claim, as when a message is
// in the queue twice and another handler has the other one. The claim finds
// it stale: no call, and the message is acknowledged.
func TestAMessageThatIsStaleAtItsClaim(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	b.exec("update outbox set published_at = now() where delivery_id = $1", email)
	b.flush()
	taken := make(chan struct{})
	db := &beforeClaim{DB: b.db, do: func() {
		defer close(taken)
		if c, err := delivery.ClaimDelivery(context.Background(), b.db, delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 1}, time.Now()); err != nil || c.Outcome != delivery.Claimed {
			t.Errorf("the other claim: %s, %v", c.Outcome, err)
		}
	}}
	w := b.run(quick(), db)
	select {
	case <-taken:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not try to claim the row")
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if n := b.provider.count(); n != 0 {
		t.Errorf("the provider got %d calls for a row that somebody else has", n)
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message is back in its queue: it was not acknowledged")
	}
}

// A message that no worker can read is rejected, and the broker puts it into
// the dead letter queue of its channel. The messages behind it are handled.
func TestAMessageThatCannotBeReadGoesToTheDeadLetterQueue(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	for _, body := range []string{"not a message", `{"delivery_id": 5}`} {
		b.publish(broker.SendQueue(broker.SMS), body)
	}
	b.flush()
	b.run(quick(), nil)
	b.until(sms, delivery.Sent)

	dead, err := b.ch.Consume(broker.DeadLetterQueue(broker.SMS), "", true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for range 2 {
		select {
		case d := <-dead:
			got[string(d.Body)] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("the dead letter queue has %v, want both messages that cannot be read", got)
		}
	}
	if !got["not a message"] || !got[`{"delivery_id": 5}`] {
		t.Errorf("the dead letter queue has %v", got)
	}
	if said := b.log.String(); strings.Count(said, "a message that cannot be read goes to the dead letter queue") != 2 {
		t.Errorf("the log: %q", said)
	}
}

// Consent is read at the claim: a row whose consent is gone is skipped
// without a call, and its message is done with.
func TestARowWhoseConsentIsGoneGetsNoCall(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	b.exec("update channel_consents set allowed = false where channel = 'sms'")
	b.flush()
	w := b.run(quick(), nil)
	if r := b.until(sms, delivery.Skipped); r.attempts != 0 || r.lastError != delivery.NoConsent {
		t.Errorf("the row is %+v", r)
	}
	b.until(email, delivery.Sent)
	if calls := b.provider.got(sms); len(calls) != 0 {
		t.Errorf("the provider was called for an address without consent: %+v", calls)
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message is back in its queue: it was not acknowledged")
	}
}

// While a channel is paused its messages wait, unacknowledged, and the call
// is made when the pause is over. The other channel goes on.
func TestAPausedChannelIsWaitedFor(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	paused := time.Now().Add(800 * time.Millisecond)
	if err := delivery.PauseChannel(context.Background(), b.db, broker.SMS, paused); err != nil {
		t.Fatal(err)
	}
	b.flush()
	db := &shaky{DB: b.db}
	b.run(quick(), db)
	b.until(email, delivery.Sent)
	if at := b.provider.got(email)[0].at; !at.Before(paused) {
		t.Errorf("the e-mail waited for the pause of the SMS channel: it was called %v after its end", at.Sub(paused))
	}
	if r := b.row(sms); r.state != delivery.Queued {
		t.Errorf("the SMS is %s while its channel is paused, want queued", r.state)
	}
	b.until(sms, delivery.Sent)
	if at := b.provider.got(sms)[0].at; at.Before(paused) {
		t.Errorf("the SMS was called %v before the pause was over", paused.Sub(at))
	}
	// It waited, it did not ask the database again and again: one look for
	// each message, and one more for the SMS after the pause.
	if n := db.looks.Load(); n != 3 {
		t.Errorf("the worker looked at the rows %d times, want 3", n)
	}
}

// A message that comes before its row is due waits for the rest of the time,
// and is counted: the broker is meant to hold it.
func TestAMessageThatComesEarlyWaits(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.provider.answer(sms, delivery.Result{Kind: delivery.Retryable, Error: "503 outage"})
	b.flush()
	cfg := quick()
	cfg.Backoff.Unit = 500 * time.Millisecond // the repeat is due half a second after the call
	w := b.run(cfg, nil)
	waiting := b.until(sms, delivery.RetryWait)
	// The repeat, without the delivery time that the relay would give it.
	b.publish(broker.RetryQueue(broker.SMS), delivery.Message{DeliveryID: sms, Channel: broker.SMS, AttemptNo: 2})
	if r := b.until(sms, delivery.Sent); r.attempts != 2 {
		t.Errorf("the row is %+v", r)
	}
	calls := b.provider.got(sms)
	if len(calls) != 2 || calls[1].at.Before(waiting.due) {
		t.Errorf("the repeat was called %v before the row was due", waiting.due.Sub(calls[len(calls)-1].at))
	}
	if n := w.w.Early(); n != 1 {
		t.Errorf("%d messages were counted as early, want 1", n)
	}
}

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

// The whole way through the dead letter queue. The provider fails for six
// calls: the row is dead, its campaign can be completed, and one message
// lies in the dead letter queue. The redrive puts the row back and clears
// the queue, and the next call goes through, after one more failure, under
// the same key. The e-mail has lost its consent meanwhile and gets no call.
func TestTheWayThroughTheDeadLetterQueue(t *testing.T) {
	b := start(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	sms, email := b.approve()
	outage := slices.Repeat([]delivery.Result{{Kind: delivery.Retryable, Error: "503 outage"}}, delivery.MaxCalls)
	b.provider.answer(sms, append(outage, delivery.Result{Kind: delivery.Retryable, Error: "503 once more"})...)
	b.provider.answer(email, outage...)
	relayed := make(chan error, 1)
	go func() { relayed <- b.relay.Run(ctx, b.db, 10*time.Millisecond, slog.New(slog.DiscardHandler)) }()
	cfg := quick()
	cfg.Backoff.Unit = 10 * time.Millisecond
	b.run(cfg, nil)
	for _, id := range []string{sms, email} {
		if r := b.until(id, delivery.Dead); r.attempts != 6 || r.attemptNo != 6 || len(b.provider.got(id)) != 6 {
			t.Errorf("the row is %+v after %d calls, want dead after six", r, len(b.provider.got(id)))
		}
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		eventually(t, 5*time.Second, "one message is in "+broker.DeadLetterQueue(channel), func() bool { return b.ready(broker.DeadLetterQueue(channel)) == 1 })
	}
	if n, err := delivery.CompleteCampaigns(ctx, b.db); err != nil || n != 1 {
		t.Errorf("%d campaigns were completed, %v; want the one whose rows are dead", n, err)
	}
	b.exec("update channel_consents set allowed = false where channel = 'email'")

	var campaign int64
	if err := b.db.QueryRow(ctx, "select campaign_id from deliveries where id = $1", sms).Scan(&campaign); err != nil {
		t.Fatal(err)
	}
	if back, err := delivery.Redrive(ctx, b.db, campaign, time.Now()); err != nil || len(back) != 2 {
		t.Fatalf("%v, %v", back, err)
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		if done, err := deadletter.Clear(ctx, b.conn, b.db, channel, slog.New(slog.DiscardHandler)); err != nil || done != (deadletter.Cleared{Dropped: 1}) {
			t.Errorf("%s: %+v, %v; want its one message dropped", channel, done, err)
		}
	}
	if r := b.until(sms, delivery.Sent); r.attempts != 2 || r.attemptNo != 8 || len(b.provider.got(sms)) != 8 {
		t.Errorf("the SMS is %+v after %d calls, want sent at the second call after the redrive", r, len(b.provider.got(sms)))
	}
	if r := b.until(email, delivery.Skipped); len(b.provider.got(email)) != 6 {
		t.Errorf("the e-mail is %+v after %d calls, want no call without consent", r, len(b.provider.got(email)))
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		if n := b.ready(broker.DeadLetterQueue(channel)); n != 0 {
			t.Errorf("%d messages are left in %s", n, broker.DeadLetterQueue(channel))
		}
	}
	stop()
	if err := <-relayed; err != nil {
		t.Errorf("the relay ended with %v", err)
	}
}

// The answer to the first call is lost: the provider has the message, and
// nobody here knows. Then the provider is closed until the row is dead. After
// the redrive the key says that the message was accepted long ago: the row is
// sent, and the customer has one message. This one runs against the mock
// provider itself.
func TestALostAnswerOutlivesTheDeadLetterQueue(t *testing.T) {
	b := start(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	record, err := pgxpool.New(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer record.Close()
	if err := mock.CreateSchema(ctx, record); err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(mock.New(record, mock.Config{Limit: 100, RetryAfter: mock.RetryAfterSeconds, LostRate: 1}))
	defer web.Close()
	client, err := sender.New(web.URL, time.Second, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	control := func(seconds int) {
		t.Helper()
		response, err := http.Post(web.URL+"/control/outage", "application/json", strings.NewReader(fmt.Sprintf(`{"seconds": %d}`, seconds)))
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
	}
	// The outage begins with the first acceptance, so that no repeat gets through.
	sms, email := b.approve()
	b.exec("update outbox set published_at = now() where delivery_id = $1", email)
	closing := senderFunc(func(ctx context.Context, id string, m sender.Message) delivery.Result {
		result := client.Send(ctx, id, m)
		if len(b.provider.got(id)) == 0 {
			control(3600)
		}
		_ = b.provider.Send(ctx, id, m) // counts the call
		return result
	})
	relayed := make(chan error, 1)
	go func() { relayed <- b.relay.Run(ctx, b.db, 10*time.Millisecond, slog.New(slog.DiscardHandler)) }()
	cfg := quick()
	cfg.Backoff.Unit = 10 * time.Millisecond
	conn := testbroker.Dial(t, b.vhost)
	w, err := New(conn, b.db, closing, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- w.Run(ctx) }()

	if r := b.until(sms, delivery.Dead); !r.maybe || r.attempts != 6 {
		t.Errorf("the row is %+v, want dead with the mark of the lost answer", r)
	}
	control(0)
	var campaign int64
	if err := b.db.QueryRow(ctx, "select campaign_id from deliveries where id = $1", sms).Scan(&campaign); err != nil {
		t.Fatal(err)
	}
	if back, err := delivery.Redrive(ctx, b.db, campaign, time.Now()); err != nil || back[broker.SMS] != 1 {
		t.Fatal(back, err)
	}
	if r := b.until(sms, delivery.Sent); r.attempts != 1 || !r.maybe {
		t.Errorf("the row is %+v, want sent at the first call after the redrive", r)
	}
	var results string
	if err := record.QueryRow(ctx, "select string_agg(result, ' ' order by id) from requests").Scan(&results); err != nil {
		t.Fatal(err)
	}
	if results != "accepted outage outage outage outage outage replayed" {
		t.Errorf("the provider wrote down %q", results)
	}
	stop()
	for what, end := range map[string]chan error{"relay": relayed, "worker": ended} {
		if err := <-end; err != nil {
			t.Errorf("the %s ended with %v", what, err)
		}
	}
}

type senderFunc func(ctx context.Context, id string, m sender.Message) delivery.Result

func (f senderFunc) Send(ctx context.Context, id string, m sender.Message) delivery.Result {
	return f(ctx, id, m)
}

// A queue loses its messages. The rows stay open, and nothing repairs them
// by itself. Asked for again, they go out, each with one call, also when a
// message was not lost after all and comes twice.
func TestLostMessagesAreAskedForAgain(t *testing.T) {
	ctx := context.Background()
	b := start(t)
	sms, email := b.approve()
	b.flush()
	eventually(t, 5*time.Second, "both messages are in their queues", func() bool {
		return b.ready(broker.SendQueue(broker.SMS)) == 1 && b.ready(broker.SendQueue(broker.Email)) == 1
	})
	if n, err := b.ch.QueuePurge(broker.SendQueue(broker.SMS), false); err != nil || n != 1 {
		t.Fatalf("%d messages were lost, %v", n, err)
	}
	var campaign int64
	if err := b.db.QueryRow(ctx, "select campaign_id from deliveries where id = $1", sms).Scan(&campaign); err != nil {
		t.Fatal(err)
	}
	if asked, err := delivery.Republish(ctx, b.db, campaign, time.Second, time.Now().Add(time.Minute)); err != nil || len(asked) != 2 {
		t.Fatalf("%v, %v", asked, err)
	}
	b.flush()
	b.run(quick(), nil)
	for _, id := range []string{sms, email} {
		b.until(id, delivery.Sent)
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		eventually(t, 5*time.Second, "no message is left", func() bool { return b.ready(broker.SendQueue(channel)) == 0 })
	}
	if a, e := len(b.provider.got(sms)), len(b.provider.got(email)); a != 1 || e != 1 {
		t.Errorf("%d and %d calls, want one for each row", a, e)
	}
}

// shaky is a database that fails when a test says so: a look, the opening of
// a transaction and a statement of its own, each by its number. A
// transaction can also hang, until its caller gives up. onFail runs at every
// failure.
type shaky struct {
	DB
	looks, begins, execs       atomic.Int32
	failLook, failTx, failExec map[int32]bool
	hangLook, hangTx           map[int32]bool
	failures                   atomic.Int32
	onFail                     func()
}

var errShaky = errors.New("the database does not answer")

func (s *shaky) fail() error {
	s.failures.Add(1)
	if s.onFail != nil {
		s.onFail()
	}
	return errShaky
}

type failedRow struct{ err error }

func (r failedRow) Scan(...any) error { return r.err }

func (s *shaky) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	n := s.looks.Add(1)
	if s.hangLook[n] {
		<-ctx.Done()
		return failedRow{ctx.Err()}
	}
	if s.failLook[n] {
		return failedRow{s.fail()}
	}
	return s.DB.QueryRow(ctx, sql, args...)
}

func (s *shaky) Begin(ctx context.Context) (pgx.Tx, error) {
	n := s.begins.Add(1)
	if s.hangTx[n] {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if s.failTx[n] {
		return nil, s.fail()
	}
	return s.DB.Begin(ctx)
}

func (s *shaky) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if s.failExec[s.execs.Add(1)] {
		return pgconn.CommandTag{}, s.fail()
	}
	return s.DB.Exec(ctx, sql, args...)
}

// The database fails at the look, at the claim and at the writing of the
// result. The message is kept through all of it and acknowledged at the end,
// and the provider is called once: a result that cannot be written is
// written later, the call is not made again.
func TestAFailureOfTheDatabaseIsWaitedOut(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	// One message only, so that the numbers below are its steps: the e-mail
	// of the approval never gets into its queue.
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &shaky{DB: b.db,
		failLook: map[int32]bool{1: true},          // the first look
		failTx:   map[int32]bool{1: true, 3: true}, // the first claim, and the first try to write the result
	}
	w := b.run(quick(), db)
	if r := b.until(sms, delivery.Sent); r.attempts != 1 {
		t.Errorf("the row is %+v", r)
	}
	// After each failure the worker waits before it tries again: a database
	// that is in trouble is not asked a thousand times a second.
	if took := time.Since(w.started); took < 3*quick().Pause {
		t.Errorf("three failures of the database were over after %v, with a pause of %v after each", took, quick().Pause)
	}
	if n := db.failures.Load(); n != 3 {
		t.Fatalf("the database failed %d times, want 3: the test did not reach every step", n)
	}
	if calls := b.provider.got(sms); len(calls) != 1 {
		t.Errorf("the provider got %d calls, want 1", len(calls))
	}
	said := b.log.String()
	for _, what := range []string{"look at the row will be tried again", "claim the row will be tried again", "write the result will be tried again"} {
		if !strings.Contains(said, what) {
			t.Errorf("the log does not say %q: %q", what, said)
		}
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message is back in its queue: it was not acknowledged")
	}
}

// A write that hangs, on a database that does not answer or on a row that
// somebody else holds, is given up after its time and tried again. Without a
// limit the handler would wait there for ever, with its connection.
func TestAWriteThatHangsIsTriedAgain(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &shaky{DB: b.db, hangTx: map[int32]bool{2: true}} // the claim is the first transaction, the result the second
	cfg := quick()
	// A second, and not less: on a busy machine an ordinary claim can take a
	// few hundred milliseconds, and a claim that runs into its limit while it
	// commits leaves a row that is claimed and gets no call.
	cfg.Write = time.Second
	w := b.run(cfg, db)
	if r := b.until(sms, delivery.Sent); r.attempts != 1 {
		t.Errorf("the row is %+v", r)
	}
	if took := time.Since(w.started); took < time.Second {
		t.Errorf("the row was sent after %v, before the write that hung had its second", took)
	}
	if n := b.provider.count(); n != 1 {
		t.Errorf("the provider got %d calls, want 1", n)
	}
	if said := b.log.String(); !strings.Contains(said, "write the result will be tried again") {
		t.Errorf("the log: %q", said)
	}
}

// The same for the claim, the first transaction of a message. A stop does not
// end a claim that has begun, so its own time is the only limit it has.
func TestAClaimThatHangsIsTriedAgain(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &shaky{DB: b.db, hangTx: map[int32]bool{1: true}}
	cfg := quick()
	cfg.Write = time.Second
	w := b.run(cfg, db)
	if r := b.until(sms, delivery.Sent); r.attempts != 1 {
		t.Errorf("the row is %+v", r)
	}
	if took := time.Since(w.started); took < time.Second {
		t.Errorf("the row was sent after %v, before the claim that hung had its second", took)
	}
	if n := b.provider.count(); n != 1 {
		t.Errorf("the provider got %d calls, want 1", n)
	}
	if said := b.log.String(); !strings.Contains(said, "claim the row will be tried again") {
		t.Errorf("the log: %q", said)
	}
}

// The same for the look at a row, the first question a message asks: it has
// its time too, and is asked again.
func TestALookThatHangsIsTriedAgain(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &shaky{DB: b.db, hangLook: map[int32]bool{1: true}}
	cfg := quick()
	cfg.Write = time.Second
	w := b.run(cfg, db)
	if r := b.until(sms, delivery.Sent); r.attempts != 1 {
		t.Errorf("the row is %+v", r)
	}
	if took := time.Since(w.started); took < time.Second {
		t.Errorf("the row was sent after %v, before the look that hung had its second", took)
	}
	if said := b.log.String(); !strings.Contains(said, "look at the row will be tried again") {
		t.Errorf("the log: %q", said)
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

// committing is a database in which the first commit of a transaction goes
// through and looks lost to a caller that has given up meanwhile: before it
// commits it runs a function, and afterwards it reports what the caller's
// context says. That is a claim whose answer the worker does not wait for.
type committing struct {
	DB
	once   atomic.Bool
	before func()
}

func (c *committing) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := c.DB.Begin(ctx)
	if err != nil || !c.once.CompareAndSwap(false, true) {
		return tx, err
	}
	return committingTx{tx, c.before}, nil
}

type committingTx struct {
	pgx.Tx
	before func()
}

func (c committingTx) Commit(ctx context.Context) error {
	c.before()
	if err := c.Tx.Commit(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	return ctx.Err()
}

// The stop comes while a claim is being committed. The claim is not given
// up: its row is claimed in PostgreSQL either way, and a worker that walked
// away would leave it claimed and never called, for the sweeper to count as
// a call that may have arrived. The call is made and its result written,
// like any call that is on its way at a stop.
func TestAStopDuringAClaimDoesNotLeaveTheRowBehind(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &committing{DB: b.db}
	var w *running
	ready := make(chan struct{})
	db.before = func() {
		<-ready
		w.cancel()
	}
	w = b.run(quick(), db)
	close(ready)
	if err := w.ended(10 * time.Second); err != nil {
		t.Errorf("the worker ended with %v", err)
	}
	if r := b.row(sms); r.state != delivery.Sent || r.attempts != 1 {
		t.Errorf("the row whose claim was on its way at the stop is %+v, want sent", r)
	}
	if n := b.provider.count(); n != 1 {
		t.Errorf("the provider got %d calls, want 1", n)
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

// A worker that is told to stop lets the call that is on its way end and
// writes its result, and puts back the message it had not claimed.
func TestAStopLetsACallFinishAndPutsTheRestBack(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	// The e-mail waits for its channel, unacknowledged; the SMS is called,
	// and the provider takes its time.
	if err := delivery.PauseChannel(context.Background(), b.db, broker.Email, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	b.provider.hold = release
	b.flush()
	w := b.run(quick(), nil)
	select {
	case <-b.provider.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the provider was not called")
	}
	eventually(t, 5*time.Second, "the e-mail is taken out of its queue", func() bool { return b.ready(broker.SendQueue(broker.Email)) == 0 })

	w.cancel()
	select {
	case err := <-w.done:
		t.Fatalf("the worker ended with %v while a call was on its way", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := w.ended(5 * time.Second); err != nil {
		t.Errorf("the worker ended with %v, want no error after a stop", err)
	}
	if r := b.row(sms); r.state != delivery.Sent {
		t.Errorf("the SMS whose call was on its way is %s, want sent", r.state)
	}
	if r := b.row(email); r.state != delivery.Queued {
		t.Errorf("the e-mail that was not claimed is %s, want queued", r.state)
	}
	eventually(t, 5*time.Second, "the e-mail is back in its queue", func() bool { return b.ready(broker.SendQueue(broker.Email)) == 1 })
	back, err := b.ch.Consume(broker.SendQueue(broker.Email), "", true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-back:
		// Put back, not lost with a channel that closed: the broker counts the
		// second as a failed delivery, and drops a message after twenty.
		if failed, counted := d.Headers["x-delivery-count"]; counted {
			t.Errorf("the message that was put back counts %v failed deliveries: %v", failed, d.Headers)
		}
		if !d.Redelivered {
			t.Error("the message in the queue is not the one that was put back")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the e-mail did not come back")
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message of the SMS, which was sent, is back in its queue")
	}
}

// A call that does not come back in the time it is given does not keep the
// worker from ending.
func TestAStopDoesNotWaitForEver(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	release := make(chan struct{})
	defer close(release)
	b.provider.hold = release
	b.flush()
	cfg := quick()
	cfg.Grace = 300 * time.Millisecond
	w := b.run(cfg, nil)
	eventually(t, 5*time.Second, "both calls are on their way", func() bool { return b.provider.count() == 2 })
	stopped := time.Now()
	if err := w.stop(); err != nil {
		t.Errorf("the worker ended with %v", err)
	}
	if took := time.Since(stopped); took < 300*time.Millisecond || took > 3*time.Second {
		t.Errorf("the worker took %v to end, with 300 ms for the calls on their way", took)
	}
	if r := b.row(sms); r.state != delivery.Sending {
		t.Errorf("the row is %s, want still claimed: its call has not come back", r.state)
	}
	if said := b.log.String(); !strings.Contains(said, "calls are still on their way") {
		t.Errorf("the log: %q", said)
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

// When a queue is gone the broker cancels its consumer. The worker cannot go
// on as if nothing had happened: it ends, with an error, and at once, also
// while a handler of that consumer waits for a paused channel.
func TestTheWorkerEndsWhenTheBrokerCancelsAConsumer(t *testing.T) {
	b := start(t)
	queue := broker.RetryQueue(broker.Email)
	b.waiting(queue, broker.Email)
	w := b.run(quick(), nil)
	eventually(t, 5*time.Second, "a handler holds the message", func() bool { return b.ready(queue) == 0 })
	if _, err := b.ch.QueueDelete(queue, false, false, false); err != nil {
		t.Fatal(err)
	}
	err := w.ended(10 * time.Second)
	if err == nil || !strings.Contains(err.Error(), "the broker cancelled the consumer of "+queue) {
		t.Errorf("the worker ended with %v, want an error that names the queue", err)
	}
}

// A queue is missing when the worker starts. It does not run with the
// consumers it could start: it ends with the error, and what those had been
// given by the broker goes back to its queue.
func TestAWorkerThatCannotReadAQueueDoesNotStart(t *testing.T) {
	b := start(t)
	b.approve()
	b.flush()
	if _, err := b.ch.QueueDelete(broker.RetryQueue(broker.Email), false, false, false); err != nil {
		t.Fatal(err)
	}
	w := b.run(quick(), nil)
	err := w.ended(10 * time.Second)
	if err == nil || !strings.Contains(err.Error(), broker.RetryQueue(broker.Email)) {
		t.Errorf("the worker ended with %v, want an error that names the queue it cannot read", err)
	}
	for _, queue := range []string{broker.SendQueue(broker.SMS), broker.SendQueue(broker.Email)} {
		eventually(t, 5*time.Second, "the message of "+queue+" is in its queue", func() bool { return b.ready(queue) == 1 })
	}
	if n := b.provider.count(); n != 0 {
		t.Errorf("the provider got %d calls from a worker that did not start", n)
	}
}

// Without its connection the worker ends, with an error, also while a handler
// waits.
func TestTheWorkerEndsWhenItsConnectionIsClosed(t *testing.T) {
	b := start(t)
	queue := broker.SendQueue(broker.SMS)
	b.waiting(queue, broker.SMS)
	w := b.run(quick(), nil)
	eventually(t, 5*time.Second, "a handler holds the message", func() bool { return b.ready(queue) == 0 })
	b.reading()
	if err := w.conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.ended(10 * time.Second); err == nil || !strings.Contains(err.Error(), "was closed") {
		t.Errorf("the worker ended with %v, want the error of a closed channel", err)
	}
	eventually(t, 5*time.Second, "the message is back in its queue", func() bool { return b.ready(queue) == 1 })
}

// The broker closes the connection itself, as it does after a restart, or
// when a consumer kept a message for half an hour. The worker ends, and its
// error has what the broker said, for whoever reads the log.
func TestTheWorkerEndsWithTheReasonOfTheBroker(t *testing.T) {
	b := start(t)
	w := b.run(quick(), nil)
	b.reading()
	// The connection of the test and the connection of the worker.
	testbroker.Drop(t, b.vhost, 2, "the test closes it")
	if err := w.ended(10 * time.Second); err == nil || !strings.Contains(err.Error(), "was closed") || !strings.Contains(err.Error(), "the test closes it") {
		t.Errorf("the worker ended with %v, want the error of a closed channel with the reason of the broker", err)
	}
}

// A message is acknowledged after its result is written, not before. A worker
// that dies in the middle of a call leaves the message to the broker, which
// gives it to the next worker; there the row decides.
func TestAMessageIsNotAcknowledgedBeforeItsResult(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("update channel_consents set allowed = false where channel = 'email'")
	release := make(chan struct{})
	defer close(release)
	b.provider.hold = release
	b.flush()
	w := b.run(quick(), nil)
	select {
	case <-b.provider.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the provider was not called")
	}
	queue := broker.SendQueue(broker.SMS)
	if n := b.ready(queue); n != 0 {
		t.Fatalf("%d messages are in the queue while the call is on its way", n)
	}
	// The worker is gone, all at once.
	if err := w.conn.Close(); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "the message of the call that was on its way is back in its queue", func() bool { return b.ready(queue) == 1 })
	if r := b.row(sms); r.state != delivery.Sending {
		t.Errorf("the row is %s, want still claimed", r.state)
	}
}

// kinds are the two kinds of queue of a channel, each with a way to give it
// a number of its own. The retry queue has its own rate and its own number
// of handlers; a test with one kind only would not notice a retry queue that
// was given the numbers of the send queue.
var kinds = map[string]struct {
	queue string
	// set gives the queue the value and the other kind another one.
	rate     func(c *Config, mine, other float64)
	handlers func(c *Config, mine, other int)
}{
	"first attempts": {
		queue:    broker.SendQueue(broker.SMS),
		rate:     func(c *Config, mine, other float64) { c.SendRate, c.RetryRate = mine, other },
		handlers: func(c *Config, mine, other int) { c.SendHandlers, c.RetryHandlers = mine, other },
	},
	"repeats": {
		queue:    broker.RetryQueue(broker.SMS),
		rate:     func(c *Config, mine, other float64) { c.RetryRate, c.SendRate = mine, other },
		handlers: func(c *Config, mine, other int) { c.RetryHandlers, c.SendHandlers = mine, other },
	},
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

// The worker takes no more messages out of a queue than it has handlers for:
// the rest stays in the broker, where another worker can get it, and where a
// pause does not pile it up in memory.
func TestNoMoreMessagesAreTakenThanAreInWork(t *testing.T) {
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			b := start(t)
			release := make(chan struct{})
			defer close(release)
			b.provider.hold = release
			b.direct(kind.queue, 6)
			cfg := quick()
			kind.handlers(&cfg, 2, 5)
			b.run(cfg, nil)
			eventually(t, 5*time.Second, "two calls are on their way", func() bool { return b.provider.count() == 2 })
			time.Sleep(300 * time.Millisecond) // time for a third, if the worker took one
			if n := b.ready(kind.queue); n != 4 {
				t.Errorf("%d of six messages wait in the queue with two handlers at work, want 4", n)
			}
			if n := b.provider.count(); n != 2 {
				t.Errorf("%d calls are on their way with two handlers", n)
			}
		})
	}
}

// A consumer makes no call in the time after its first message: it may have
// taken the queue over from a worker whose calls are still on their way.
func TestTheFirstCallOfAConsumerIsHeld(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.flush()
	cfg := quick()
	cfg.Hold = 600 * time.Millisecond
	w := b.run(cfg, nil)
	b.until(sms, delivery.Sent)
	if held := b.provider.got(sms)[0].at.Sub(w.started); held < 600*time.Millisecond {
		t.Errorf("the first call came %v after the worker started, with a hold of 600 ms", held)
	}
}

// The calls of one queue keep to its rate, with several handlers at work.
func TestTheCallsOfAQueueKeepToItsRate(t *testing.T) {
	const messages, perSecond = 16, 50
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			b := start(t)
			ids := b.direct(kind.queue, messages)
			cfg := quick()
			kind.rate(&cfg, perSecond, 1000)
			b.run(cfg, nil)
			var at []time.Time
			for _, id := range ids {
				b.until(id, delivery.Sent)
				at = append(at, b.provider.got(id)[0].at)
			}
			first, last := at[0], at[0]
			for _, moment := range at {
				if moment.Before(first) {
					first = moment
				}
				if moment.After(last) {
					last = moment
				}
			}
			// A turn is never early. A call follows its turn after the claim,
			// which takes a few milliseconds and not the same for every call,
			// so the test allows the calls to lie a little closer than their
			// turns.
			shortest := time.Duration(messages-1) * time.Second / perSecond
			if took := last.Sub(first); took < shortest-30*time.Millisecond || took > 5*time.Second {
				t.Errorf("%d calls at %d a second lie %v apart from first to last, want about %v", messages, perSecond, took, shortest)
			}
		})
	}
}

// The database holds up the claims for a moment and then answers them all at
// once. The calls go out one after the other all the same.
func TestCallsDoNotGoTogetherAfterTheDatabaseWaited(t *testing.T) {
	const messages, perSecond = 8, 20
	ctx := context.Background()
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			b := start(t)
			ids := b.direct(kind.queue, messages)
			cfg := quick()
			kind.rate(&cfg, perSecond, 1000)
			kind.handlers(&cfg, messages, 1)
			// A connection for each claim that waits. A pool has as many as the
			// machine has processors, and four at least, if nothing is said.
			many := b.db.Config()
			many.MaxConns = messages + 4
			wide, err := pgxpool.NewWithConfig(ctx, many)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(wide.Close)
			// Reading is allowed, and a claim is not.
			tx, err := b.db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, "lock table deliveries in exclusive mode"); err != nil {
				t.Fatal(err)
			}
			b.run(cfg, wide)
			eventually(t, 5*time.Second, "every claim waits", func() bool {
				var waiting int
				if err := b.db.QueryRow(ctx, "select count(*) from pg_locks where relation = 'deliveries'::regclass and not granted").Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				return waiting == messages
			})
			if n := b.provider.count(); n != 0 {
				t.Fatalf("%d calls before a claim", n)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			var at []time.Time
			for _, id := range ids {
				b.until(id, delivery.Sent)
				at = append(at, b.provider.got(id)[0].at)
			}
			slices.SortFunc(at, time.Time.Compare)
			shortest := time.Duration(messages-1) * time.Second / perSecond
			if took := at[len(at)-1].Sub(at[0]); took < shortest-30*time.Millisecond {
				t.Errorf("%d calls at %d a second came within %v, want about %v", messages, perSecond, took, shortest)
			}
		})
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

func TestAWorkerNeedsItsNumbers(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	for what, change := range map[string]func(*Config){
		"no rate for first attempts": func(c *Config) { c.SendRate = 0 },
		"no rate for repeats":        func(c *Config) { c.RetryRate = -1 },
		"no handler":                 func(c *Config) { c.SendHandlers = 0 },
		"no handler for repeats":     func(c *Config) { c.RetryHandlers = 0 },
		"no pause":                   func(c *Config) { c.Pause = 0 },
		"no time for a write":        func(c *Config) { c.Write = 0 },
		"a hold of less than none":   func(c *Config) { c.Hold = -time.Second },
		"no unit for the wait":       func(c *Config) { c.Backoff.Unit = 0 },
		"no dice for the wait":       func(c *Config) { c.Backoff.Random = nil },
	} {
		cfg := DefaultConfig()
		change(&cfg)
		if _, err := New(nil, nil, nil, cfg, quiet); err == nil {
			t.Errorf("%s: a worker was made", what)
		}
	}
	if _, err := New(nil, nil, nil, DefaultConfig(), quiet); err != nil {
		t.Errorf("the worker of the plan: %v", err)
	}
}
