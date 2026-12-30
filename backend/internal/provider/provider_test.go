package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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

func sms(text string) message {
	return message{Channel: SMS, Address: "905321110001", Text: text}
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

func (h *harness) try(key string, m message) (int, http.Header, error) {
	body, err := json.Marshal(m)
	if err != nil {
		return 0, nil, err
	}
	request, err := http.NewRequest(http.MethodPost, h.url+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	response, err := http.DefaultClient.Do(request)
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

func (h *harness) expect(what string, key string, m message, status int, want ...string) {
	h.t.Helper()
	if got, _ := h.send(key, m); got != status {
		h.t.Errorf("%s: status %d, want %d", what, got, status)
	}
	if got := h.record(key); !slices.Equal(got, want) {
		h.t.Errorf("%s: the record of %s is %v, want %v", what, key, got, want)
	}
}

// The provider accepts a hundred requests in any second, and the second is
// one that slides: it starts wherever one looks.
func TestTheHundredAndFirstAcceptanceInASecondIsRefused(t *testing.T) {
	h := start(t, quiet())
	for i := range 60 {
		if status, _ := h.send(fmt.Sprintf("a%d", i), sms("hello")); status != http.StatusOK {
			t.Fatalf("request %d of the first sixty: status %d", i, status)
		}
	}
	h.clock.Add(600 * time.Millisecond)
	for i := range 40 {
		if status, _ := h.send(fmt.Sprintf("b%d", i), sms("hello")); status != http.StatusOK {
			t.Fatalf("request %d of the next forty: status %d", i, status)
		}
	}
	status, header := h.send("c0", sms("hello"))
	if status != http.StatusTooManyRequests {
		t.Fatalf("the 101st request in one second: status %d, want 429", status)
	}
	if got := header.Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After is %q, want 1: the first sixty leave the second in 400 ms", got)
	}
	if got := h.record("c0"); !slices.Equal(got, []string{RateLimited}) {
		t.Errorf("the record of the refused request is %v", got)
	}
	// The other channel has a limit of its own.
	if status, _ := h.send("e0", message{Channel: Email, Address: "one@example.com", Text: "hello"}); status != http.StatusOK {
		t.Errorf("an e-mail while the SMS limit is used up: status %d", status)
	}
	// 399 ms later the first sixty are still inside the second.
	h.clock.Add(399 * time.Millisecond)
	if status, _ := h.send("c1", sms("hello")); status != http.StatusTooManyRequests {
		t.Errorf("999 ms after the first sixty: status %d, want 429", status)
	}
	// One millisecond more and they are a second old: sixty places are free.
	h.clock.Add(time.Millisecond)
	for i := range 60 {
		if status, _ := h.send(fmt.Sprintf("d%d", i), sms("hello")); status != http.StatusOK {
			t.Fatalf("request %d after the first sixty left: status %d", i, status)
		}
	}
	if status, _ := h.send("d60", sms("hello")); status != http.StatusTooManyRequests {
		t.Errorf("the 61st then: status %d, want 429", status)
	}
	if got := h.count("select count(*) from accepted_keys where channel = 'sms'"); got != 160 {
		t.Errorf("%d SMS were accepted, want 160", got)
	}
}

// Of several requests that arrive together with one key, exactly one is
// accepted. The others get the same answer and are recorded as repeats.
func TestRequestsWithOneKeyAtTheSameMoment(t *testing.T) {
	h := start(t, quiet())
	const together = 12
	statuses := make([]int, together)
	errs := make([]error, together)
	var begin, done sync.WaitGroup
	begin.Add(1)
	for i := range together {
		done.Add(1)
		go func() {
			defer done.Done()
			begin.Wait()
			statuses[i], _, errs[i] = h.try("same", sms("hello"))
		}()
	}
	begin.Done()
	done.Wait()
	for i := range together {
		if errs[i] != nil || statuses[i] != http.StatusOK {
			t.Errorf("request %d: status %d, %v", i, statuses[i], errs[i])
		}
	}
	record := h.record("same")
	accepted := 0
	for _, result := range record {
		if result == Accepted {
			accepted++
		} else if result != Replayed {
			t.Errorf("the record has a line %q", result)
		}
	}
	if accepted != 1 || len(record) != together {
		t.Errorf("the record has %d lines, %d of them accepted; want %d and 1", len(record), accepted, together)
	}
	if got := h.count("select count(*) from accepted_keys where key = 'same'"); got != 1 {
		t.Errorf("the key is stored %d times", got)
	}
}

func TestTheSameKeyWithOtherContentIsAConflict(t *testing.T) {
	h := start(t, quiet())
	mail := message{Channel: Email, Address: "one@example.com", Subject: "Offer", Text: "hello"}
	h.expect("the first", "k", mail, http.StatusOK, Accepted)

	other := mail
	other.Text = "goodbye"
	h.expect("another text", "k", other, http.StatusUnprocessableEntity, Accepted, Conflict)
	other = mail
	other.Subject = "Another offer"
	h.expect("another subject", "k", other, http.StatusUnprocessableEntity, Accepted, Conflict, Conflict)
	other = mail
	other.Address = "two@example.com"
	h.expect("another address", "k", other, http.StatusUnprocessableEntity, Accepted, Conflict, Conflict, Conflict)
	other = message{Channel: SMS, Address: mail.Address, Subject: mail.Subject, Text: mail.Text}
	h.expect("another channel", "k", other, http.StatusUnprocessableEntity, Accepted, Conflict, Conflict, Conflict, Conflict)

	// What was accepted is still accepted, and the same message is a repeat.
	h.expect("the first again", "k", mail, http.StatusOK, Accepted, Conflict, Conflict, Conflict, Conflict, Replayed)
	// Two parts that would look alike when run together are told apart.
	h.expect("a subject that ends where the text began", "k2", message{Channel: Email, Address: "a@example.com", Subject: "ab", Text: "c"}, http.StatusOK, Accepted)
	h.expect("the same letters, cut elsewhere", "k2", message{Channel: Email, Address: "a@example.com", Subject: "a", Text: "bc"}, http.StatusUnprocessableEntity, Accepted, Conflict)
}

// During an outage the provider is closed: it does not look at the key, so a
// key it took before gets 503 as well, and the answer does not wait.
func TestAnOutageComesBeforeTheKey(t *testing.T) {
	cfg := quiet()
	cfg.DelayMin, cfg.DelayMax = 50*time.Millisecond, 50*time.Millisecond
	h := start(t, cfg)
	var pauses atomic.Int32
	h.sleeps(func(time.Duration) { pauses.Add(1) })

	h.expect("before the outage", "k", sms("hello"), http.StatusOK, Accepted)
	h.control("outage", SMS, 180)
	pauses.Store(0)
	h.expect("a known key in the outage", "k", sms("hello"), http.StatusServiceUnavailable, Accepted, Outage)
	h.expect("a new key in the outage", "n", sms("hello"), http.StatusServiceUnavailable, Outage)
	if n := pauses.Load(); n != 0 {
		t.Errorf("an answer in the outage waited %d times; it has to come at once", n)
	}
	if got := h.count("select count(*) from accepted_keys where key = 'n'"); got != 0 {
		t.Errorf("a request in the outage left its key behind")
	}
	// The other channel is open.
	h.expect("an e-mail in the SMS outage", "e", message{Channel: Email, Address: "one@example.com", Text: "hello"}, http.StatusOK, Accepted)

	h.clock.Add(179 * time.Second)
	h.expect("one second before the end", "k", sms("hello"), http.StatusServiceUnavailable, Accepted, Outage, Outage)
	h.clock.Add(time.Second)
	h.expect("after the outage", "k", sms("hello"), http.StatusOK, Accepted, Outage, Outage, Replayed)
	h.expect("the new key after the outage", "n", sms("hello"), http.StatusOK, Outage, Accepted)
}

// A key that was accepted before is answered before the limit, a throttle
// and the injected faults are looked at.
func TestAKnownKeyComesBeforeTheLimitAndAThrottle(t *testing.T) {
	h := start(t, quiet())
	for i := range 100 {
		if status, _ := h.send(fmt.Sprintf("k%d", i), sms("hello")); status != http.StatusOK {
			t.Fatalf("request %d: status %d", i, status)
		}
	}
	h.expect("a new key with the limit used up", "new", sms("hello"), http.StatusTooManyRequests, RateLimited)
	h.expect("a known key with the limit used up", "k7", sms("hello"), http.StatusOK, Accepted, Replayed)

	h.clock.Add(2 * time.Second)
	h.control("throttle", "", 30)
	status, header := h.send("new", sms("hello"))
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "30" {
		t.Errorf("a new key in a throttle of 30 seconds: status %d, Retry-After %q", status, header.Get("Retry-After"))
	}
	if got := h.record("new"); !slices.Equal(got, []string{RateLimited, Throttled}) {
		t.Errorf("the record of the new key is %v", got)
	}
	h.expect("a known key in the throttle", "k7", sms("hello"), http.StatusOK, Accepted, Replayed, Replayed)
	// A throttle is for both channels when the command names none.
	if status, _ := h.send("mail", message{Channel: Email, Address: "one@example.com", Text: "hello"}); status != http.StatusTooManyRequests {
		t.Errorf("an e-mail in a throttle of both channels: status %d", status)
	}

	// Every fault switched on: the known key still gets its answer.
	h.clock.Add(31 * time.Second)
	failing := quiet()
	failing.RetryableRate = 1
	h.set(failing)
	h.expect("a known key when every new request fails", "k7", sms("hello"), http.StatusOK, Accepted, Replayed, Replayed, Replayed)
	h.expect("a new key then", "new", sms("hello"), http.StatusInternalServerError, RateLimited, Throttled, RetryableError)
}

// A request that was refused leaves no key behind: the same key is taken as
// new when it comes again.
func TestARefusedRequestLeavesNoKey(t *testing.T) {
	cases := []struct {
		name   string
		set    func(*Config)
		status int
		result string
	}{
		{"a retryable error", func(c *Config) { c.RetryableRate = 1 }, http.StatusInternalServerError, RetryableError},
		{"a permanent error", func(c *Config) { c.PermanentRate = 1 }, http.StatusBadRequest, PermanentError},
		{"an injected 429", func(c *Config) { c.ThrottleRate = 1 }, http.StatusTooManyRequests, Throttled},
	}
	for _, c := range cases {
		cfg := quiet()
		c.set(&cfg)
		h := start(t, cfg)
		status, header := h.send("k", sms("hello"))
		if status != c.status {
			t.Errorf("%s: status %d, want %d", c.name, status, c.status)
		}
		if c.status == http.StatusTooManyRequests && header.Get("Retry-After") != "1" {
			t.Errorf("%s: Retry-After %q, want 1", c.name, header.Get("Retry-After"))
		}
		if got := h.count("select count(*) from accepted_keys"); got != 0 {
			t.Errorf("%s left %d keys behind", c.name, got)
		}
		h.set(quiet())
		h.expect(c.name+", and then the same key again", "k", sms("hello"), http.StatusOK, c.result, Accepted)
	}
}

// "Accepted, but the answer is lost": the provider has the message, the
// sender gets no answer, and the next try with the same key is a repeat.
func TestALostAnswer(t *testing.T) {
	cfg := quiet()
	cfg.LostRate = 1
	h := start(t, cfg)
	if status, _, err := h.try("k", sms("hello")); err == nil {
		t.Fatalf("the sender got an answer with status %d, although it was to be lost", status)
	}
	if got := h.count("select count(*) from requests where key = 'k' and result = 'accepted' and lost_response"); got != 1 {
		t.Errorf("the record has %d accepted lines with a lost answer for the key, want 1", got)
	}
	h.set(quiet())
	h.expect("the same key again", "k", sms("hello"), http.StatusOK, Accepted, Replayed)
}

// Every request is in the record, also one the provider cannot read, and its
// time is the moment it arrived, not the moment of the answer.
func TestTheRecordHasEveryRequestAtTheMomentItArrived(t *testing.T) {
	cfg := quiet()
	cfg.DelayMin, cfg.DelayMax = 80*time.Millisecond, 80*time.Millisecond
	h := start(t, cfg)
	// Waiting moves the clock, as it would in a real provider.
	h.sleeps(h.clock.Add)
	arrived := h.clock.Now()

	h.expect("a message", "k", sms("hello"), http.StatusOK, Accepted)
	var at time.Time
	if err := h.pool.QueryRow(context.Background(), "select arrived_at from requests where key = 'k'").Scan(&at); err != nil {
		t.Fatal(err)
	}
	if !at.Equal(arrived) {
		t.Errorf("the record says %v, the request arrived at %v", at, arrived)
	}
	if !h.clock.Now().Equal(arrived.Add(80 * time.Millisecond)) {
		t.Errorf("the answer did not take its 80 ms: the clock is at %v", h.clock.Now())
	}

	unreadable := []struct {
		name string
		key  string
		m    message
	}{
		{"no key", "", sms("hello")},
		{"no text", "x1", message{Channel: SMS, Address: "905321110001"}},
		{"no address", "x2", message{Channel: SMS, Text: "hello"}},
		{"a channel that does not exist", "x3", message{Channel: "push", Address: "905321110001", Text: "hello"}},
		// What PostgreSQL cannot store as text. The record still gets its line.
		{"a NUL in the address", "x4", message{Channel: SMS, Address: "9053\x00", Text: "hello"}},
		{"a NUL as the channel", "x5", message{Channel: "\x00", Address: "905321110001", Text: "hello"}},
		{"a NUL in the text", "x6", message{Channel: SMS, Address: "905321110001", Text: "hel\x00lo"}},
		{"a key that is not text", "x7\xff", sms("hello")},
	}
	for _, u := range unreadable {
		if status, _ := h.send(u.key, u.m); status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", u.name, status)
		}
	}
	if got := h.count("select count(*) from requests where result = 'permanent_error' and status = 400"); got != len(unreadable) {
		t.Errorf("the record has %d lines for requests it could not read, want %d", got, len(unreadable))
	}
	if got := h.count("select count(*) from accepted_keys"); got != 1 {
		t.Errorf("%d keys are stored, want only the one that was accepted", got)
	}
}

func TestRetryAfter(t *testing.T) {
	arrived := time.Date(2026, 12, 30, 9, 0, 0, 250_000_000, time.UTC)
	server := New(nil, Config{RetryAfter: RetryAfterSeconds})
	for wait, want := range map[time.Duration]string{
		100 * time.Millisecond:  "1",
		time.Second:             "1",
		1001 * time.Millisecond: "2",
		30 * time.Second:        "30",
		time.Hour:               "60",
	} {
		if got := server.retryAfter(arrived, wait); got != want {
			t.Errorf("a wait of %v as seconds: %q, want %q", wait, got, want)
		}
	}

	// A date is rounded up to a full second, so it has not passed on arrival,
	// but never past the longest wait: an hour becomes 59.75 seconds here.
	server = New(nil, Config{RetryAfter: RetryAfterDate})
	for wait, want := range map[time.Duration]time.Time{
		30 * time.Second:         time.Date(2026, 12, 30, 9, 0, 31, 0, time.UTC),
		29750 * time.Millisecond: time.Date(2026, 12, 30, 9, 0, 30, 0, time.UTC),
		100 * time.Millisecond:   time.Date(2026, 12, 30, 9, 0, 2, 0, time.UTC),
		time.Hour:                time.Date(2026, 12, 30, 9, 1, 0, 0, time.UTC),
	} {
		text := server.retryAfter(arrived, wait)
		got, err := http.ParseTime(text)
		if err != nil {
			t.Errorf("a wait of %v as a date: %q is not an HTTP date: %v", wait, text, err)
			continue
		}
		if !got.Equal(want) {
			t.Errorf("a wait of %v as a date: %v, want %v", wait, got, want)
		}
	}

	// Mixed: one of each, in turn.
	server = New(nil, Config{RetryAfter: RetryAfterMixed})
	first, second := server.retryAfter(arrived, 5*time.Second), server.retryAfter(arrived, 5*time.Second)
	_, firstIsDate := http.ParseTime(first)
	_, secondIsDate := http.ParseTime(second)
	if (firstIsDate == nil) == (secondIsDate == nil) {
		t.Errorf("mixed gave %q and then %q; want one number and one date", first, second)
	}
}

// An outage that a command switched on is still on after the provider was
// started again.
func TestAnOutageOutlivesARestart(t *testing.T) {
	h := start(t, quiet())
	h.control("outage", SMS, 180)
	h.control("throttle", Email, 180)

	again := New(h.pool, quiet())
	again.now = h.clock.Now
	again.sleep = func(time.Duration) {}
	if err := again.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(again)
	defer web.Close()
	restarted := &harness{t: t, server: again, url: web.URL, pool: h.pool, clock: h.clock}
	if status, _ := restarted.send("k", sms("hello")); status != http.StatusServiceUnavailable {
		t.Errorf("an SMS after the restart: status %d, want 503", status)
	}
	if status, _ := restarted.send("m", message{Channel: Email, Address: "one@example.com", Text: "hello"}); status != http.StatusTooManyRequests {
		t.Errorf("an e-mail after the restart: status %d, want 429", status)
	}
	// Zero seconds switch it off.
	restarted.control("outage", SMS, 0)
	if status, _ := restarted.send("k", sms("hello")); status != http.StatusOK {
		t.Errorf("an SMS after the outage was switched off: status %d", status)
	}
}

func TestEnsureDatabase(t *testing.T) {
	ctx := context.Background()
	base := testdb.New(t)
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(u.Path, "/") + "_provider"
	u.Path = "/" + name
	t.Cleanup(func() {
		conn, err := pgx.Connect(ctx, base)
		if err != nil {
			t.Errorf("connect to remove %s: %v", name, err)
			return
		}
		defer func() { _ = conn.Close(ctx) }()
		if _, err := conn.Exec(ctx, "drop database if exists "+name+" with (force)"); err != nil {
			t.Errorf("remove %s: %v", name, err)
		}
	})

	// Several providers start together on a server that does not have the database.
	errs := make([]error, 4)
	var done sync.WaitGroup
	for i := range errs {
		done.Add(1)
		go func() {
			defer done.Done()
			errs[i] = EnsureDatabase(ctx, u.String())
		}()
	}
	done.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("start %d: %v", i, err)
		}
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := CreateSchema(ctx, pool); err != nil {
		t.Fatalf("the database is there, but its tables cannot be made: %v", err)
	}
	// With the database and its tables there, both do nothing.
	if err := EnsureDatabase(ctx, u.String()); err != nil {
		t.Errorf("a second start: %v", err)
	}
	if err := CreateSchema(ctx, pool); err != nil {
		t.Errorf("a second start: %v", err)
	}
}

// Requests are answered at the same time, so one that arrived earlier can
// reach the limit later. The limit has to hold all the same.
func TestTheLimitHoldsWhenArrivalsOvertake(t *testing.T) {
	t0 := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	w := &window{limit: 2}
	w.take(t0)
	w.take(t0)
	if ok, _ := w.take(t0.Add(1001 * time.Millisecond)); !ok {
		t.Fatal("a request a full second later was refused")
	}
	if ok, _ := w.take(t0.Add(999 * time.Millisecond)); ok {
		t.Error("three acceptances within 999 ms with a limit of 2")
	}

	w = &window{limit: 1}
	w.take(t0)
	if ok, _ := w.take(t0.Add(time.Second)); !ok {
		t.Fatal("a request a full second later was refused")
	}
	if ok, _ := w.take(t0.Add(999 * time.Millisecond)); ok {
		t.Error("two acceptances within one millisecond with a limit of 1")
	}
	// Only a look ahead sees this one: the later request was taken first.
	w = &window{limit: 1}
	if ok, _ := w.take(t0.Add(time.Second)); !ok {
		t.Fatal("the first request was refused")
	}
	if ok, wait := w.take(t0.Add(999 * time.Millisecond)); ok || wait != 1001*time.Millisecond {
		t.Errorf("a request one millisecond before an accepted one: taken %v, wait %v; want refused, and 1.001 s until that one is a second old", ok, wait)
	}
	// A moment that was given back is free again.
	w.giveBack(t0.Add(time.Second))
	if ok, _ := w.take(t0.Add(1500 * time.Millisecond)); !ok {
		t.Error("the room that was given back was not free")
	}
	// Two seconds on, nothing of all that counts.
	if ok, _ := w.take(t0.Add(4 * time.Second)); !ok {
		t.Error("a request seconds later was refused")
	}
	if len(w.times) != 1 {
		t.Errorf("%d moments are kept, want only the last", len(w.times))
	}
}

// A sender that gives up while the provider is still busy is in the record
// all the same.
func TestARequestIsRecordedWhenTheSenderGivesUp(t *testing.T) {
	cfg := quiet()
	cfg.DelayMin, cfg.DelayMax = time.Millisecond, time.Millisecond
	h := start(t, cfg)
	h.expect("the first", "k", sms("hello"), http.StatusOK, Accepted)
	h.sleeps(func(time.Duration) { time.Sleep(400 * time.Millisecond) })
	body, err := json.Marshal(sms("hello"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Idempotency-Key", "k")
	if response, err := http.DefaultClient.Do(request); err == nil {
		_ = response.Body.Close()
		t.Fatal("the sender was meant to give up")
	}
	time.Sleep(700 * time.Millisecond)
	if got := h.record("k"); !slices.Equal(got, []string{Accepted, Replayed}) {
		t.Errorf("the record is %v, want accepted and replayed", got)
	}
}

// Go's own client sends a request again by itself when a connection it has
// used before closes without a byte. The lost answer must not be hidden by
// that: the sender has to see it.
func TestALostAnswerOnAConnectionThatWasUsedBefore(t *testing.T) {
	h := start(t, quiet())
	h.send("warm", sms("hello"))
	cfg := quiet()
	cfg.LostRate = 1
	h.set(cfg)
	if status, _, err := h.try("k", sms("hello")); err == nil {
		t.Errorf("the sender got status %d; the record is %v", status, h.record("k"))
	}
	if got := h.record("k"); !slices.Equal(got, []string{Accepted}) {
		t.Errorf("the record is %v, want one accepted line", got)
	}
}

// overlap sends one request while another request with the same key is being
// accepted: the row of the other is written and not committed yet. It returns
// the status of the answer.
func (h *harness) overlap(key string, held, sent message) int {
	h.t.Helper()
	ctx := context.Background()
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "insert into accepted_keys (key, channel, address, fingerprint, accepted_at) values ($1, $2, $3, $4, $5)",
		key, held.Channel, held.Address, held.fingerprint(), h.clock.Now()); err != nil {
		h.t.Fatal(err)
	}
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
	if err := tx.Commit(ctx); err != nil {
		h.t.Fatal(err)
	}
	got := <-done
	if got.err != nil {
		h.t.Fatal(got.err)
	}
	return got.status
}

// The limit counts acceptances. A request that turns out to be a repeat of
// one that was accepted a moment earlier uses none of it.
func TestARepeatDoesNotUseUpTheLimit(t *testing.T) {
	cfg := quiet()
	cfg.Limit = 1
	h := start(t, cfg)
	m := sms("hello")
	if status := h.overlap("same", m, m); status != http.StatusOK {
		t.Errorf("the repeat: status %d, want 200", status)
	}
	if got := h.record("same"); !slices.Equal(got, []string{Replayed}) {
		t.Fatalf("the record of the key is %v, want one replayed line", got)
	}
	if status, _ := h.send("new", m); status != http.StatusOK {
		t.Errorf("a new key: status %d, although the only request so far was a repeat", status)
	}
}

// The same moment, with another message under the key. The request passed
// the first look at the key, because the other was not committed yet; it has
// to find the conflict at its own insert, and must not get the 200 of a
// message the provider never took.
func TestAConflictWithARequestThatIsBeingAccepted(t *testing.T) {
	cfg := quiet()
	cfg.Limit = 1
	h := start(t, cfg)
	if status := h.overlap("same", sms("the other text"), sms("hello")); status != http.StatusUnprocessableEntity {
		t.Errorf("another message under a key that is being accepted: status %d, want 422", status)
	}
	if got := h.record("same"); !slices.Equal(got, []string{Conflict}) {
		t.Errorf("the record of the key is %v, want one conflict line", got)
	}
	if status, _ := h.send("new", sms("hello")); status != http.StatusOK {
		t.Errorf("a new key: status %d, although a conflict is no acceptance", status)
	}
}

// A key of any length could not be written: PostgreSQL does not index a text
// of some thousand bytes, so the insert would fail, into the keys and into
// the record. The provider would answer 500, which a sender repeats, for a
// request that can never succeed, and the record would have no line.
func TestAKeyThatIsTooLong(t *testing.T) {
	h := start(t, quiet())
	raw := make([]byte, 6000)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	long := base64.StdEncoding.EncodeToString(raw) // 8000 bytes that do not compress
	// Not with send: it would print the whole key when it fails.
	if status, _, err := h.try(long, sms("hello")); err != nil || status != http.StatusBadRequest {
		t.Errorf("a key of %d bytes: status %d, %v; want 400", len(long), status, err)
	}
	if got := h.record(long[:MaxKey]); !slices.Equal(got, []string{PermanentError}) {
		t.Errorf("the record under the first %d bytes of the key: %v, want one line", MaxKey, got)
	}
	if n := h.count("select count(*) from accepted_keys"); n != 0 {
		t.Errorf("%d keys were accepted, want none", n)
	}
	// The longest key that is taken.
	h.expect("a key of exactly the limit", strings.Repeat("k", MaxKey), sms("hello"), http.StatusOK, Accepted)
	if status, _ := h.send(strings.Repeat("k", MaxKey+1), sms("hello")); status != http.StatusBadRequest {
		t.Errorf("a key one byte over the limit: status %d, want 400", status)
	}
	// In an outage the provider is closed, also for such a key.
	h.control("outage", SMS, 60)
	if status, _, err := h.try("o"+long, sms("hello")); err != nil || status != http.StatusServiceUnavailable {
		t.Errorf("a key that is too long in an outage: status %d, %v; want 503", status, err)
	}
}

// A 429 that takes long to arrive must not name a moment that has passed.
func TestARetryAfterDateHasNotPassedAfterASlowAnswer(t *testing.T) {
	cfg := quiet()
	cfg.ThrottleRate, cfg.SlowRate = 1, 1
	cfg.SlowDelay = 5500 * time.Millisecond
	cfg.RetryAfter = RetryAfterDate
	h := start(t, cfg)
	h.sleeps(h.clock.Add)
	_, header := h.send("k", sms("hello"))
	at, err := http.ParseTime(header.Get("Retry-After"))
	if err != nil {
		t.Fatal(err)
	}
	if !at.After(h.clock.Now()) {
		t.Errorf("Retry-After is %v, and it is already %v", at, h.clock.Now())
	}
}

// An outage of more seconds than a duration can hold would end in the past
// and never start. The provider refuses it; the command does not report
// success.
func TestAnOutageLongerThanADayIsRefused(t *testing.T) {
	h := start(t, quiet())
	for _, seconds := range []string{"86401", "10000000000"} {
		response, err := http.Post(h.url+"/control/outage", "application/json",
			strings.NewReader(`{"channel": "sms", "seconds": `+seconds+`}`))
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusBadRequest {
			t.Errorf("an outage of %s seconds: status %d, want 400", seconds, response.StatusCode)
		}
	}
	h.control("outage", SMS, MaxControlSeconds)
	if status, _ := h.send("k", sms("hello")); status != http.StatusServiceUnavailable {
		t.Errorf("a message in an outage of a day: status %d, want 503", status)
	}
	// A time below zero does not end it, and a channel that does not exist
	// is not closed without a word.
	for _, body := range []string{`{"channel": "sms", "seconds": -1}`, `{"channel": "push", "seconds": 60}`} {
		for _, control := range []string{"outage", "throttle"} {
			response, err := http.Post(h.url+"/control/"+control, "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			_ = response.Body.Close()
			if response.StatusCode != http.StatusBadRequest {
				t.Errorf("%s with %s: status %d, want 400", control, body, response.StatusCode)
			}
		}
	}
	if status, _ := h.send("k2", sms("hello")); status != http.StatusServiceUnavailable {
		t.Errorf("a message after controls that were refused: status %d, want still 503", status)
	}
}

// An outage comes before everything else, also before the question whether
// the rest of the request can be read.
func TestAnOutageComesBeforeARequestThatCannotBeRead(t *testing.T) {
	h := start(t, quiet())
	h.control("outage", SMS, 60)
	if status, _ := h.send("", sms("hello")); status != http.StatusServiceUnavailable {
		t.Errorf("an SMS without a key in the outage: status %d, want 503", status)
	}
	if status, _ := h.send("k", message{Channel: SMS, Address: "905321110001"}); status != http.StatusServiceUnavailable {
		t.Errorf("an SMS without a text in the outage: status %d, want 503", status)
	}
	// One field of the wrong kind does not hide the channel.
	request, err := http.NewRequest(http.MethodPost, h.url+"/v1/messages", strings.NewReader(`{"channel": "sms", "address": "905321110001", "text": 5}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Idempotency-Key", "k3")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("an SMS with a number as its text in the outage: status %d, want 503", response.StatusCode)
	}
	// Without a channel nobody knows which outage it would be.
	if status, _ := h.send("k2", message{Address: "905321110001", Text: "hello"}); status != http.StatusBadRequest {
		t.Errorf("a message without a channel: status %d, want 400", status)
	}
}

// The time an answer takes: between the two bounds, not always the same, and
// now and then the long one.
func TestTheTimeAnAnswerTakes(t *testing.T) {
	cfg := quiet()
	cfg.DelayMin, cfg.DelayMax = 20*time.Millisecond, 150*time.Millisecond
	h := start(t, cfg)
	var mu sync.Mutex
	var waits []time.Duration
	h.sleeps(func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		waits = append(waits, d)
	})
	for i := range 80 {
		h.send(fmt.Sprintf("k%d", i), sms("hello"))
	}
	mu.Lock()
	spread := slices.Clone(waits)
	waits = nil
	mu.Unlock()
	if len(spread) != 80 {
		t.Fatalf("80 answers waited %d times", len(spread))
	}
	if low, high := slices.Min(spread), slices.Max(spread); low < cfg.DelayMin || high > cfg.DelayMax || low == high {
		t.Errorf("the answers took between %v and %v; want different times from %v to %v", low, high, cfg.DelayMin, cfg.DelayMax)
	}

	cfg.SlowRate, cfg.SlowDelay = 1, 5500*time.Millisecond
	h.set(cfg)
	h.send("slow", sms("hello"))
	mu.Lock()
	defer mu.Unlock()
	if len(waits) != 1 || waits[0] != 5500*time.Millisecond {
		t.Errorf("a slow answer waited %v, want one wait of 5.5 s", waits)
	}
}

// A request that reaches the limit more than a second behind a later one can
// no longer be checked: the moments around it are forgotten. It is refused.
func TestTheLimitRefusesWhatItCanNoLongerCheck(t *testing.T) {
	t0 := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	w := &window{limit: 1}
	w.take(t0)
	w.take(t0.Add(3 * time.Second))
	if ok, _ := w.take(t0.Add(500 * time.Millisecond)); ok {
		t.Error("a request from 500 ms after an accepted one was accepted, three seconds late")
	}

	w = &window{limit: 1}
	w.take(t0.Add(3 * time.Second))
	first, _ := w.take(t0)
	second, wait := w.take(t0)
	if first || second {
		t.Errorf("requests that came three seconds late were accepted: %v, %v", first, second)
	}
	if wait != time.Second {
		t.Errorf("the wait for a request that came too late is %v, want one second", wait)
	}
	// Exactly a second behind can still be checked.
	if ok, _ := w.take(t0.Add(2 * time.Second)); !ok {
		t.Error("a request exactly a second behind the newest one was refused")
	}
}

// A request that the limit refuses is looked up once more: its key may have
// been accepted while it was on its way to the limit, and then it is a
// repeat, which is never refused.
func TestARefusalByTheLimitLooksAtTheKeyOnceMore(t *testing.T) {
	cfg := quiet()
	cfg.Limit = 1
	h := start(t, cfg)
	room := h.server.windows[SMS]
	room.mu.Lock()
	locked := true
	defer func() {
		if locked {
			room.mu.Unlock()
		}
	}()
	done := make(chan int, 1)
	go func() {
		status, _, _ := h.try("late", sms("hello"))
		done <- status
	}()
	time.Sleep(400 * time.Millisecond) // the request has passed the first lookup and waits for the limit

	// Meanwhile another request with the key is accepted and uses up the limit.
	m := sms("hello")
	if _, err := h.pool.Exec(context.Background(), "insert into accepted_keys (key, channel, address, fingerprint, accepted_at) values ('late', $1, $2, $3, $4)",
		m.Channel, m.Address, m.fingerprint(), h.clock.Now()); err != nil {
		t.Fatal(err)
	}
	room.times = append(room.times, h.clock.Now())
	room.newest = h.clock.Now()
	room.mu.Unlock()
	locked = false

	if status := <-done; status != http.StatusOK {
		t.Errorf("status %d, want 200: the key was accepted before the limit refused", status)
	}
	if got := h.record("late"); !slices.Equal(got, []string{Replayed}) {
		t.Errorf("the record is %v, want one replayed line", got)
	}
}

// The sender gives up while the provider waits for its database. The request
// goes on and is recorded: the provider does not work with the sender's
// patience.
func TestARequestIsRecordedWhenTheSenderGivesUpDuringTheDatabase(t *testing.T) {
	h := start(t, quiet())
	ctx := context.Background()
	// Another request with the key is being accepted: its row is written and
	// not committed, so the insert of this request has to wait for it.
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	m := sms("hello")
	if _, err := tx.Exec(ctx, "insert into accepted_keys (key, channel, address, fingerprint, accepted_at) values ('k', $1, $2, $3, $4)",
		m.Channel, m.Address, m.fingerprint(), h.clock.Now()); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	patience, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(patience, http.MethodPost, h.url+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Idempotency-Key", "k")
	if response, err := http.DefaultClient.Do(request); err == nil {
		_ = response.Body.Close()
		t.Fatal("the sender was meant to give up")
	}
	time.Sleep(200 * time.Millisecond)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var got []string
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = h.record("k"); len(got) > 0 {
			break
		}
	}
	if !slices.Equal(got, []string{Replayed}) {
		t.Errorf("the record is %v, want one replayed line", got)
	}
}

// post sends a body as it is, and returns the status of the answer whatever
// the answer holds.
func (h *harness) post(key, body string) int {
	h.t.Helper()
	request, err := http.NewRequest(http.MethodPost, h.url+"/v1/messages", strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	request.Header.Set("Idempotency-Key", key)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		h.t.Fatal(err)
	}
	_ = response.Body.Close()
	return response.StatusCode
}

// Bytes that are not UTF-8 inside the body. Go's decoder replaces each of
// them with the same sign and says nothing: the provider would accept the
// message, and another text under the same key would look like a repeat of
// it. Such a body is one the provider cannot read.
func TestBytesThatAreNotUTF8InsideTheBody(t *testing.T) {
	h := start(t, quiet())
	for _, text := range []string{"\xff", "\xfe"} {
		body := `{"channel": "sms", "address": "905321110001", "text": "` + text + `"}`
		if status := h.post("k", body); status != http.StatusBadRequest {
			t.Errorf("a text of the byte %x: status %d, want 400", text, status)
		}
	}
	if got := h.record("k"); !slices.Equal(got, []string{PermanentError, PermanentError}) {
		t.Errorf("the record of the key is %v, want two requests that were not read", got)
	}
	if n := h.count("select count(*) from accepted_keys"); n != 0 {
		t.Errorf("%d keys were accepted", n)
	}
	// The channel is still seen: in an outage the answer is that of an outage.
	h.control("outage", SMS, 60)
	if status := h.post("k2", "{\"channel\": \"sms\", \"address\": \"905321110001\", \"text\": \"\xff\"}"); status != http.StatusServiceUnavailable {
		t.Errorf("such a body in an outage: status %d, want 503", status)
	}
}

// The same through the back door: half of a pair of escapes is plain ASCII
// in the body, and the decoder makes the same sign of it.
func TestHalfAPairOfEscapesInsideTheBody(t *testing.T) {
	h := start(t, quiet())
	for _, text := range []string{`\ud800`, `\ud801`, `a\udc00b`} {
		body := `{"channel": "sms", "address": "905321110001", "text": "` + text + `"}`
		if status := h.post("k", body); status != http.StatusBadRequest {
			t.Errorf("a text of %s: status %d, want 400", text, status)
		}
	}
	if got := h.record("k"); !slices.Equal(got, []string{PermanentError, PermanentError, PermanentError}) {
		t.Errorf("the record of the key is %v, want three requests that were not read", got)
	}
	// A whole pair is a letter like any other.
	h.expect("a pair of escapes", "k2", sms("\U0001F600"), http.StatusOK, Accepted)
	if status := h.post("k2", `{"channel": "sms", "address": "905321110001", "text": "\ud83d\ude00"}`); status != http.StatusOK {
		t.Errorf("the same letter written as a pair of escapes: status %d, want the 200 of a repeat", status)
	}
}

// The provider reads a body up to its limit and no further. A longer one is
// a 400, also in an outage and also when its first part is a whole message:
// the provider did not read it, so it does not know the channel.
func TestABodyThatIsTooLong(t *testing.T) {
	h := start(t, quiet())
	message := `{"channel": "sms", "address": "905321110001", "text": "hello"}`
	padded := func(length int) string { return message + strings.Repeat(" ", length-len(message)) }
	if status := h.post("k1", padded(MaxBody)); status != http.StatusOK {
		t.Errorf("a body of exactly the limit: status %d, want 200", status)
	}
	if status := h.post("k2", padded(MaxBody+1)); status != http.StatusBadRequest {
		t.Errorf("a body one byte over the limit: status %d, want 400", status)
	}
	h.control("outage", SMS, 60)
	if status := h.post("k3", padded(MaxBody+1)); status != http.StatusBadRequest {
		t.Errorf("a body over the limit in an outage: status %d, want 400", status)
	}
	if status := h.post("k4", padded(MaxBody)); status != http.StatusServiceUnavailable {
		t.Errorf("a body of exactly the limit in an outage: status %d, want 503", status)
	}
	if n := h.count("select count(*) from accepted_keys"); n != 1 {
		t.Errorf("%d keys were accepted, want the one of the body that was read", n)
	}
}

// The limit counts acceptances. A request that had its place in the second
// and then could not be written, because the database failed, gives the
// place back: otherwise failed writes would use the limit up with nothing
// accepted.
func TestAPlaceIsGivenBackWhenTheDatabaseFails(t *testing.T) {
	cfg := quiet()
	cfg.Limit = 1
	h := start(t, cfg)
	ctx := context.Background()
	// The record cannot be written. The request gets as far as its place in
	// the second and the insert of its key, and fails after that.
	if _, err := h.pool.Exec(ctx, "alter table requests rename to requests_gone"); err != nil {
		t.Fatal(err)
	}
	if status := h.post("k1", `{"channel": "sms", "address": "905321110001", "text": "hello"}`); status != http.StatusInternalServerError {
		t.Fatalf("a request while the record cannot be written: status %d, want 500", status)
	}
	if _, err := h.pool.Exec(ctx, "alter table requests_gone rename to requests"); err != nil {
		t.Fatal(err)
	}
	if n := h.count("select count(*) from accepted_keys"); n != 0 {
		t.Fatalf("%d keys were accepted although the record could not be written", n)
	}
	// The clock has not moved: the second is still the same one.
	if status, _ := h.send("k2", sms("hello")); status != http.StatusOK {
		t.Errorf("a new key in the same second: status %d, although the only request so far was not accepted", status)
	}
}

// The order inside the third step: a throttle, then an injected fault, then
// the limit. An answer that the provider injects is none of its acceptances,
// so it takes no place in the second; and while a throttle is on, the answer
// is that of the throttle, whatever the dice would say.
func TestAnInjectedFaultTakesNoPlaceInTheLimit(t *testing.T) {
	cfg := quiet()
	cfg.Limit, cfg.RetryableRate = 1, 1
	h := start(t, cfg)
	h.expect("an injected fault", "a", sms("hello"), http.StatusInternalServerError, RetryableError)
	h.control("throttle", SMS, 60)
	status, header := h.send("t", sms("hello"))
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "60" {
		t.Errorf("a new key in a throttle, with every answer set to an injected 500: status %d, Retry-After %q; want the 429 of the throttle", status, header.Get("Retry-After"))
	}
	if got := h.record("t"); !slices.Equal(got, []string{Throttled}) {
		t.Errorf("the record of that key is %v, want throttled", got)
	}
	h.control("throttle", SMS, 0)
	cfg.RetryableRate = 0
	h.set(cfg)
	// The clock has not moved: the one place of this second is still free.
	h.expect("a new key in the same second", "b", sms("hello"), http.StatusOK, Accepted)
}

// Switching off what is not on must not look like an outage to a request
// that is on its way: one that arrived a moment before the command, and
// whose body the provider is still reading.
func TestSwitchingOffIsNoOutageForARequestOnItsWay(t *testing.T) {
	for _, what := range []string{"outage", "throttle"} {
		h := start(t, quiet())
		body, write := io.Pipe()
		request, err := http.NewRequest(http.MethodPost, h.url+"/v1/messages", body)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Idempotency-Key", "k")
		type answer struct {
			status int
			err    error
		}
		done := make(chan answer, 1)
		go func() {
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				done <- answer{0, err}
				return
			}
			_ = response.Body.Close()
			done <- answer{response.StatusCode, nil}
		}()
		time.Sleep(200 * time.Millisecond) // the request has arrived, and its body has not
		h.clock.Add(time.Millisecond)
		h.control(what, SMS, 0)
		if _, err := write.Write([]byte(`{"channel": "sms", "address": "905321110001", "text": "hello"}`)); err != nil {
			t.Fatal(err)
		}
		if err := write.Close(); err != nil {
			t.Fatal(err)
		}
		got := <-done
		if got.err != nil {
			t.Fatal(got.err)
		}
		if got.status != http.StatusOK {
			t.Errorf("a request that arrived before \"%s 0\": status %d, want 200", what, got.status)
		}
		if record := h.record("k"); !slices.Equal(record, []string{Accepted}) {
			t.Errorf("the record after \"%s 0\" is %v, want one accepted line", what, record)
		}
		// What is off is stored as off, for a provider that starts again.
		if n := h.count("select count(*) from controls where channel = 'sms' and " + what + "_until is null"); n != 1 {
			t.Errorf("\"%s 0\" left a moment in the table", what)
		}
	}
}

// The dice can say "lost" for a request that then turns out to be a repeat,
// or a conflict. There is no acceptance then whose answer could be lost: the
// sender gets its answer, and the record does not call it lost.
func TestOnlyAnAcceptanceCanLoseItsAnswer(t *testing.T) {
	cfg := quiet()
	cfg.LostRate = 1
	h := start(t, cfg)
	m := sms("hello")
	if status := h.overlap("same", m, m); status != http.StatusOK {
		t.Errorf("a repeat with the dice at lost: status %d, want 200", status)
	}
	if got := h.record("same"); !slices.Equal(got, []string{Replayed}) {
		t.Errorf("the record of the key is %v, want one replayed line", got)
	}
	if status := h.overlap("other", sms("the other text"), m); status != http.StatusUnprocessableEntity {
		t.Errorf("a conflict with the dice at lost: status %d, want 422", status)
	}
	if n := h.count("select count(*) from requests where lost_response"); n != 0 {
		t.Errorf("%d lines of the record say that an answer was lost, and nothing was accepted", n)
	}
}

// The provider that compose starts is the one of the brief: a hundred a
// second, and the fault rates the README names. A test that sets its own
// limit does not notice another default.
func TestTheDefaults(t *testing.T) {
	want := Config{
		Limit:         100,
		RetryableRate: 0.02,
		PermanentRate: 0.005,
		ThrottleRate:  0.001,
		LostRate:      0.002,
		SlowRate:      0.001,
		DelayMin:      20 * time.Millisecond,
		DelayMax:      150 * time.Millisecond,
		SlowDelay:     5500 * time.Millisecond,
		RetryAfter:    RetryAfterMixed,
	}
	if got := DefaultConfig(); got != want {
		t.Errorf("the defaults are %+v, want %+v", got, want)
	}
}
