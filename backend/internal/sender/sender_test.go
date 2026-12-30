package sender

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/delivery"
)

const id = "0b0d3c0e-6a6f-4d57-9d0a-3d0f1f6a2b11"

var (
	sms   = Message{Channel: "sms", Address: "905321110001", Text: "hello"}
	email = Message{Channel: "email", Address: "one@example.com", Subject: "Offer", Text: "hello"}
)

// log collects what the client logs.
type logged struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// client returns a client for a server that answers with handler.
func client(t *testing.T, handler http.HandlerFunc) (*Client, *logged) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return to(t, server.URL, Timeout)
}

func to(t *testing.T, url string, timeout time.Duration) (*Client, *logged) {
	t.Helper()
	out := &logged{}
	c, err := New(url, timeout, slog.New(slog.NewTextHandler(out, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return c, out
}

// hangUp closes the connection of a request without an answer, after the
// request was read.
func hangUp(t *testing.T, w http.ResponseWriter, first string) {
	t.Helper()
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	_, _ = conn.Write([]byte(first))
	_ = conn.Close()
}

// The request is what the contract says: the id of the delivery as the key,
// and the channel, the address and the text. An e-mail has its subject, an
// SMS has none.
func TestTheRequest(t *testing.T) {
	type seen struct {
		method, path, key, kind string
		body                    map[string]string
	}
	var got seen
	c, _ := client(t, func(w http.ResponseWriter, r *http.Request) {
		got = seen{method: r.Method, path: r.URL.Path, key: r.Header.Get("Idempotency-Key"), kind: r.Header.Get("Content-Type")}
		if err := json.NewDecoder(r.Body).Decode(&got.body); err != nil {
			t.Error(err)
		}
	})
	for _, m := range []Message{email, sms} {
		if r := c.Send(context.Background(), id, m); r.Kind != delivery.Accepted || r.Error != "" {
			t.Fatalf("%s: the result is %+v, want accepted", m.Channel, r)
		}
		want := map[string]string{"channel": m.Channel, "address": m.Address, "text": m.Text}
		if m.Subject != "" {
			want["subject"] = m.Subject
		}
		if got.method != http.MethodPost || got.path != "/v1/messages" || got.key != id || got.kind != "application/json" {
			t.Errorf("%s: the request is %+v", m.Channel, got)
		}
		if len(got.body) != len(want) {
			t.Errorf("%s: the body is %v, want %v", m.Channel, got.body, want)
		}
		for field, value := range want {
			if got.body[field] != value {
				t.Errorf("%s: %s is %q, want %q", m.Channel, field, got.body[field], value)
			}
		}
	}
}

// Each answer of the contract, and what the retry rule is told about it.
func TestWhatAnAnswerMeans(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		kind   string
		text   string
	}{
		{200, `{"status": "accepted"}`, delivery.Accepted, ""},
		{202, ``, delivery.Accepted, ""},
		{299, ``, delivery.Accepted, ""},
		{500, `{"error": "retryable_error"}`, delivery.Retryable, "500 retryable_error"},
		{503, `{"error": "outage"}`, delivery.Retryable, "503 outage"},
		{599, `not JSON`, delivery.Retryable, "599 "},
		{400, `{"error": "permanent_error"}`, delivery.Permanent, "400 permanent_error"},
		{404, ``, delivery.Permanent, "404 Not Found"},
		{422, `{"error": "conflict"}`, delivery.Permanent, "422 conflict"},
		{499, ``, delivery.Permanent, "499 "},
		{429, `{"error": "throttled"}`, delivery.RateLimited, "429 throttled"},
		// Not in the contract: nobody can say what happened to the message.
		// A 1xx is not here: Go's client reads on past it to the answer.
		{302, ``, delivery.Unknown, "an answer the contract does not have: 302 Found"},
		{304, ``, delivery.Unknown, "an answer the contract does not have: 304 Not Modified"},
	} {
		followed := false
		client, _ := client(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/elsewhere" {
				followed = true
				return
			}
			w.Header().Set("Location", "/elsewhere")
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		got := client.Send(context.Background(), id, sms)
		if got.Kind != c.kind || got.Error != c.text {
			t.Errorf("%d: the result is %q with %q, want %q with %q", c.status, got.Kind, got.Error, c.kind, c.text)
		}
		if want := c.status == 429; (got.RetryAfter == 7*time.Second) != want {
			t.Errorf("%d: the wait is %v", c.status, got.RetryAfter)
		}
		if followed {
			t.Errorf("%d: the client went where the answer sent it", c.status)
		}
	}
}

// Retry-After comes as seconds or as a date. A number too large to count is
// the longest wait there is, not a header that cannot be read.
func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 30, 9, 0, 0, 250_000_000, time.UTC)
	for _, c := range []struct {
		header string
		wait   time.Duration
		ok     bool
	}{
		{"7", 7 * time.Second, true},
		{" 7 ", 7 * time.Second, true},
		{"0", 0, true},
		{"1800", 30 * time.Minute, true},
		{"Wed, 30 Dec 2026 09:00:08 GMT", 7750 * time.Millisecond, true},
		{"Wednesday, 30-Dec-26 09:00:08 GMT", 7750 * time.Millisecond, true},
		{"Wed, 30 Dec 2026 09:00:01 GMT", 750 * time.Millisecond, true},
		{"Fri, 31 Dec 9999 23:59:59 GMT", Longest, true},
		// Larger than a duration can hold, and larger than 64 bits.
		{"9223372037", Longest, true},
		{"9223372036854775807", Longest, true},
		{"99999999999999999999999", Longest, true},
		{"9223372036", 9223372036 * time.Second, true},
		// Nothing to obey.
		{"", 0, false},
		{"   ", 0, false},
		{"soon", 0, false},
		{"-7", 0, false},
		{"+7", 0, false},
		{"7.5", 0, false},
		{"7s", 0, false},
		{"Wed, 30 Dec 2026 09:00:00 GMT", 0, false}, // a quarter of a second ago
		{"Tue, 29 Dec 2026 09:00:08 GMT", 0, false},
	} {
		if wait, ok := retryAfter(c.header, now); wait != c.wait || ok != c.ok {
			t.Errorf("%q: %v, %v; want %v, %v", c.header, wait, ok, c.wait, c.ok)
		}
	}
}

// A 429 without a header that can be used waits a second, and says so in the
// log. A date is counted from the moment the answer is read.
func TestA429AndItsHeader(t *testing.T) {
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		header string
		wait   time.Duration
		logs   bool
	}{
		{"", time.Second, true},
		{"soon", time.Second, true},
		{"Tue, 29 Dec 2026 09:00:00 GMT", time.Second, true},
		{"30", 30 * time.Second, false},
		{"Wed, 30 Dec 2026 09:00:30 GMT", 30 * time.Second, false},
		{"99999999999999999999999", Longest, false},
	} {
		client, log := client(t, func(w http.ResponseWriter, r *http.Request) {
			if c.header != "" {
				w.Header().Set("Retry-After", c.header)
			}
			w.WriteHeader(http.StatusTooManyRequests)
		})
		client.now = func() time.Time { return now }
		got := client.Send(context.Background(), id, sms)
		if got.Kind != delivery.RateLimited || got.RetryAfter != c.wait {
			t.Errorf("%q: the result is %+v, want a wait of %v", c.header, got, c.wait)
		}
		if said := strings.Contains(log.String(), id); said != c.logs {
			t.Errorf("%q: the log is %q", c.header, log.String())
		}
	}
}

// Without a connection there was no request: the provider did not get the
// message, and nobody has to wonder whether it arrived.
func TestWithoutAConnectionTheMessageDidNotArrive(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	c, _ := to(t, "http://"+address, Timeout)
	if got := c.Send(context.Background(), id, sms); got.Kind != delivery.Retryable || !strings.Contains(got.Error, "no connection to the provider") {
		t.Errorf("the result is %+v, want retryable", got)
	}
}

// The address does not answer at all, and the time of the call runs out
// while the connection is still being made. The error is that of a call
// that took too long, and yet no request left: nobody has to wonder
// whether it arrived, and the row does not get the mark for that.
func TestAnAddressThatDoesNotAnswerGotNoRequest(t *testing.T) {
	silent := func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	c, err := newClient("http://provider.invalid:8080", 200*time.Millisecond, slog.New(slog.DiscardHandler), silent)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	got := c.Send(context.Background(), id, sms)
	if took := time.Since(started); took < 200*time.Millisecond || took > 2*time.Second {
		t.Errorf("the call took %v with a limit of 200 ms", took)
	}
	if got.Kind != delivery.Retryable || !strings.Contains(got.Error, "no connection to the provider") {
		t.Errorf("the result is %+v, want retryable: no connection was made", got)
	}
}

// No answer in time: the provider may have the message.
func TestNoAnswerInTimeIsUnknown(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-release
	}))
	defer server.Close()
	defer close(release)
	c, _ := to(t, server.URL, 200*time.Millisecond)
	started := time.Now()
	got := c.Send(context.Background(), id, sms)
	if took := time.Since(started); took < 200*time.Millisecond || took > 2*time.Second {
		t.Errorf("the call took %v with a limit of 200 ms", took)
	}
	if got.Kind != delivery.Unknown || !strings.Contains(got.Error, "no answer from the provider") {
		t.Errorf("the result is %+v, want unknown", got)
	}
}

// An answer that breaks off, before its first byte or after it: the provider
// read the request, and may have accepted it. The mock loses an answer after
// the first bytes.
func TestAnAnswerThatBreaksOffIsUnknown(t *testing.T) {
	for _, first := range []string{"", "HTTP/1.1 "} {
		c, _ := client(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			hangUp(t, w, first)
		})
		if got := c.Send(context.Background(), id, sms); got.Kind != delivery.Unknown {
			t.Errorf("an answer that ends after %q: the result is %+v, want unknown", first, got)
		}
	}
}

// Go's own client sends a request again when a connection it used before
// breaks, and a request with an Idempotency-Key is one it would send again.
// This client must not: a second call that nobody counted would be a call
// outside of the retry rule and of the rate limit.
func TestTheClientDoesNotRepeatACallByItself(t *testing.T) {
	var calls atomic.Int32
	c, _ := client(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1) == 2 {
			hangUp(t, w, "")
		}
	})
	if got := c.Send(context.Background(), id, sms); got.Kind != delivery.Accepted {
		t.Fatalf("the first call: %+v", got)
	}
	if got := c.Send(context.Background(), id, sms); got.Kind != delivery.Unknown {
		t.Errorf("the second call, which gets no answer: %+v, want unknown", got)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("the provider got %d requests for two calls", n)
	}
}

// A caller that gives up ends the call, and what the provider did with the
// request is not known.
func TestACallThatItsCallerEnds(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	c, _ := client(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(arrived)
		<-release
	})
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-arrived
		cancel()
	}()
	if got := c.Send(ctx, id, sms); got.Kind != delivery.Unknown {
		t.Errorf("the result is %+v, want unknown", got)
	}
}

func TestAClientNeedsAnAddressAndATimeLimit(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	for _, address := range []string{"", "provider:8080", "ftp://provider", "http://", "://"} {
		if _, err := New(address, Timeout, quiet); err == nil {
			t.Errorf("a client for %q was made", address)
		}
	}
	if _, err := New("http://provider:8080", 0, quiet); err == nil {
		t.Error("a client without a time limit was made")
	}
	c, err := New("http://provider:8080/", Timeout, quiet)
	if err != nil || c.endpoint != "http://provider:8080/v1/messages" {
		t.Errorf("the endpoint is %q, %v", c.endpoint, err)
	}
}
