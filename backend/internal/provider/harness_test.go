package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// clock is a time that only moves when a test moves it.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// quiet is a provider without faults and without delay: a test switches on
// the one thing it is about.
func quiet() Config {
	return Config{Limit: 100, RetryAfter: RetryAfterSeconds}
}

type harness struct {
	t      *testing.T
	server *Server
	url    string
	pool   *pgxpool.Pool
	clock  *clock

	mu      sync.Mutex
	onSleep func(time.Duration)
}

// sleeps sets what happens when the provider wants to wait. The default is
// nothing: a test does not really wait.
func (h *harness) sleeps(f func(time.Duration)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onSleep = f
}

// set changes what is set on the mock while it runs.
func (h *harness) set(cfg Config) {
	h.server.mu.Lock()
	defer h.server.mu.Unlock()
	h.server.cfg = cfg
}

// start runs a provider on a database of its own, with a clock that stands
// still and without real waiting.
func start(t *testing.T, cfg Config) *harness {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testdb.New(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := CreateSchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 12, 30, 9, 0, 0, 250_000_000, time.UTC)}
	h := &harness{t: t, pool: pool, clock: c}
	h.server = New(pool, cfg)
	h.server.now = c.Now
	h.server.sleep = func(d time.Duration) {
		h.mu.Lock()
		f := h.onSleep
		h.mu.Unlock()
		if f != nil {
			f(d)
		}
	}
	web := httptest.NewServer(h.server)
	t.Cleanup(web.Close)
	h.url = web.URL
	return h
}

// helloSMS is the body of a request that the provider can read.
const helloSMS = `{"channel": "sms", "address": "905321110001", "text": "hello"}`

func sms(text string) message {
	return message{Channel: SMS, Address: "905321110001", Text: text}
}

func email(text string) message {
	return message{Channel: Email, Address: "one@example.com", Subject: "Hello", Text: text}
}

// request is a request to send a message, ready to go.
func (h *harness) request(ctx context.Context, key string, body io.Reader) *http.Request {
	h.t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url+"/v1/messages", body)
	if err != nil {
		h.t.Fatal(err)
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	return request
}

func (h *harness) body(m message) io.Reader {
	h.t.Helper()
	body, err := json.Marshal(m)
	if err != nil {
		h.t.Fatal(err)
	}
	return bytes.NewReader(body)
}

// send posts one message and returns the status and the headers of the answer.
func (h *harness) send(key string, m message) (int, http.Header) {
	h.t.Helper()
	status, header, err := h.try(key, m)
	if err != nil {
		h.t.Fatalf("send %s: %v", key, err)
	}
	return status, header
}

// try is send for a test in which there may be no answer.
func (h *harness) try(key string, m message) (int, http.Header, error) {
	h.t.Helper()
	response, err := http.DefaultClient.Do(h.request(context.Background(), key, h.body(m)))
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = response.Body.Close() }()
	var answer map[string]string
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		return 0, nil, fmt.Errorf("the answer is not JSON: %w", err)
	}
	// A repeat must not be told apart from the first answer by its body.
	if response.StatusCode == http.StatusOK && answer["status"] != Accepted {
		return 0, nil, fmt.Errorf("a 200 with the body %v", answer)
	}
	return response.StatusCode, response.Header, nil
}

// post sends a body as it is, and returns the status of the answer whatever
// the answer holds.
func (h *harness) post(key, body string) int {
	h.t.Helper()
	response, err := http.DefaultClient.Do(h.request(context.Background(), key, strings.NewReader(body)))
	if err != nil {
		h.t.Fatal(err)
	}
	_ = response.Body.Close()
	return response.StatusCode
}

// control switches an outage or a throttle on.
func (h *harness) control(what, channel string, seconds int) {
	h.t.Helper()
	body := fmt.Sprintf(`{"channel": %q, "seconds": %d}`, channel, seconds)
	response, err := http.Post(h.url+"/control/"+what, "application/json", strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		h.t.Fatalf("switch on %s: status %d", what, response.StatusCode)
	}
}

// record returns what the provider wrote down for a key, oldest first.
func (h *harness) record(key string) []string {
	h.t.Helper()
	rows, err := h.pool.Query(context.Background(), "select result from requests where key = $1 order by id", key)
	if err != nil {
		h.t.Fatal(err)
	}
	results, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		h.t.Fatal(err)
	}
	return results
}

func (h *harness) count(sql string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// expect sends a message, and checks the status and the record of its key.
func (h *harness) expect(what string, key string, m message, status int, want ...string) {
	h.t.Helper()
	h.expectStatus(what, key, m, status)
	h.expectRecord(what, key, want...)
}

func (h *harness) expectStatus(what string, key string, m message, status int) {
	h.t.Helper()
	if got, _ := h.send(key, m); got != status {
		h.t.Errorf("%s: status %d, want %d", what, got, status)
	}
}

func (h *harness) expectRecord(what string, key string, want ...string) {
	h.t.Helper()
	if got := h.record(key); !slices.Equal(got, want) {
		h.t.Errorf("%s: the record of %s is %v, want %v", what, key, got, want)
	}
}

// expectAccepted checks how many keys were accepted in all.
func (h *harness) expectAccepted(what string, want int) {
	h.t.Helper()
	if got := h.count("select count(*) from accepted_keys"); got != want {
		h.t.Errorf("%s: %d keys were accepted, want %d", what, got, want)
	}
}

// sendMany sends so many messages, each under a key of its own, and all of
// them have to be accepted.
func (h *harness) sendMany(prefix string, n int) {
	h.t.Helper()
	for i := range n {
		if status, _ := h.send(fmt.Sprintf("%s%d", prefix, i), sms("hello")); status != http.StatusOK {
			h.t.Fatalf("message %d of %d under %q: status %d", i, n, prefix, status)
		}
	}
}

// hold begins to accept a key, as another request would, and does not commit:
// whoever comes with the same key waits until commit is called.
func (h *harness) hold(key string, m message) (commit func()) {
	h.t.Helper()
	ctx := context.Background()
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = tx.Rollback(ctx) })
	h.insertKey(tx, key, m)
	return func() {
		h.t.Helper()
		if err := tx.Commit(ctx); err != nil {
			h.t.Fatal(err)
		}
	}
}

// insertKey writes a key past the provider, into the pool or a transaction.
func (h *harness) insertKey(db interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}, key string, m message) {
	h.t.Helper()
	if _, err := db.Exec(context.Background(),
		"insert into accepted_keys (key, channel, address, fingerprint, accepted_at) values ($1, $2, $3, $4, $5)",
		key, m.Channel, m.Address, m.fingerprint(), h.clock.Now()); err != nil {
		h.t.Fatal(err)
	}
}

// giveUp sends a message and waits for the answer only so long. The answer
// has to take longer than that.
func (h *harness) giveUp(patience time.Duration, key string, m message) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	if response, err := http.DefaultClient.Do(h.request(ctx, key, h.body(m))); err == nil {
		_ = response.Body.Close()
		h.t.Fatal("the sender was meant to give up")
	}
}

// overlap sends one request while another request with the same key is being
// accepted: the row of the other is written and not committed yet. It returns
// the status of the answer.
func (h *harness) overlap(key string, held, sent message) int {
	h.t.Helper()
	commit := h.hold(key, held)
	type answer struct {
		status int
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		status, _, err := h.try(key, sent)
		done <- answer{status, err}
	}()
	time.Sleep(400 * time.Millisecond) // the request now waits for the row above
	commit()
	got := <-done
	if got.err != nil {
		h.t.Fatal(got.err)
	}
	return got.status
}
