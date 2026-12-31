package sender_test

// The client and the mock provider were both written against
// docs/provider-contract.md. These tests put them together.

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/provider"
	"github.com/rboner/i-SCC/backend/internal/sender"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

var hello = sender.Message{Channel: provider.SMS, Address: "905321110001", Text: "hello"}

// mock is a database of the provider, with as many providers on it as a test
// starts: all of them share the keys and the record.
type mock struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func newMock(t *testing.T) *mock {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := provider.CreateSchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return &mock{t: t, pool: pool}
}

// quiet is a provider without faults and without delay.
func quiet() provider.Config {
	return provider.Config{Limit: 100, RetryAfter: provider.RetryAfterSeconds}
}

// start runs a provider and returns its address and a client for it.
func (m *mock) start(cfg provider.Config) (string, *sender.Client) {
	m.t.Helper()
	web := httptest.NewServer(provider.New(m.pool, cfg))
	m.t.Cleanup(web.Close)
	client, err := sender.New(web.URL, sender.Timeout, slog.New(slog.DiscardHandler))
	if err != nil {
		m.t.Fatal(err)
	}
	return web.URL, client
}

// record returns what the provider wrote down for a key, oldest first.
func (m *mock) record(key string) []string {
	m.t.Helper()
	rows, err := m.pool.Query(context.Background(), "select result from requests where key = $1 order by id", key)
	if err != nil {
		m.t.Fatal(err)
	}
	results, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		m.t.Fatal(err)
	}
	return results
}

func (m *mock) control(address, what string, seconds int) {
	m.t.Helper()
	body := fmt.Sprintf(`{"channel": %q, "seconds": %d}`, provider.SMS, seconds)
	response, err := http.Post(address+"/control/"+what, "application/json", strings.NewReader(body))
	if err != nil {
		m.t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		m.t.Fatalf("switch on the %s: status %d", what, response.StatusCode)
	}
}

func expect(t *testing.T, what string, got delivery.Result, kind, text string) {
	t.Helper()
	if got.Kind != kind || got.Error != text {
		t.Errorf("%s: the result is %q with %q, want %q with %q", what, got.Kind, got.Error, kind, text)
	}
}

// What the provider answers, and what the client makes of it, for each line
// of the contract's table.
func TestTheClientAndTheMockAgree(t *testing.T) {
	ctx := context.Background()
	m := newMock(t)
	address, client := m.start(quiet())

	expect(t, "a new key", client.Send(ctx, "k1", hello), delivery.Accepted, "")
	expect(t, "the key again", client.Send(ctx, "k1", hello), delivery.Accepted, "")
	other := hello
	other.Text = "another text"
	expect(t, "the key with another text", client.Send(ctx, "k1", other), delivery.Permanent, "422 conflict")
	if got := m.record("k1"); !slices.Equal(got, []string{provider.Accepted, provider.Replayed, provider.Conflict}) {
		t.Errorf("the record of the key is %v", got)
	}

	// The message is one the mock can read as the client writes it: an
	// e-mail with its subject is accepted, the same key with another subject is
	// another message, and without a subject it is no e-mail.
	mail := sender.Message{Channel: provider.Email, Address: "one@example.com", Subject: "Offer", Text: "hello"}
	expect(t, "an e-mail", client.Send(ctx, "k2", mail), delivery.Accepted, "")
	mail.Subject = "Another offer"
	expect(t, "the e-mail with another subject", client.Send(ctx, "k2", mail), delivery.Permanent, "422 conflict")
	mail.Subject = ""
	expect(t, "an e-mail without a subject", client.Send(ctx, "k2b", mail), delivery.Permanent, "400 permanent_error")
	expect(t, "a message without an address", client.Send(ctx, "k3", sender.Message{Channel: provider.SMS, Text: "hello"}), delivery.Permanent, "400 permanent_error")

	// A throttle: a new key waits, and a key the provider has is answered.
	m.control(address, "throttle", 30)
	limited := client.Send(ctx, "k4", hello)
	expect(t, "a new key in a throttle", limited, delivery.RateLimited, "429 throttled")
	if limited.RetryAfter <= 0 || limited.RetryAfter > 30*time.Second {
		t.Errorf("the wait in a throttle of 30 seconds is %v", limited.RetryAfter)
	}
	expect(t, "a known key in a throttle", client.Send(ctx, "k1", hello), delivery.Accepted, "")
	m.control(address, "throttle", 0)

	// An outage: closed for every key.
	m.control(address, "outage", 30)
	expect(t, "a new key in an outage", client.Send(ctx, "k5", hello), delivery.Retryable, "503 outage")
	expect(t, "a known key in an outage", client.Send(ctx, "k1", hello), delivery.Retryable, "503 outage")
	m.control(address, "outage", 0)
	expect(t, "the key after the outage", client.Send(ctx, "k5", hello), delivery.Accepted, "")
}

// The faults the mock injects.
func TestTheFaultsOfTheMock(t *testing.T) {
	ctx := context.Background()
	m := newMock(t)
	for _, c := range []struct {
		what string
		set  func(*provider.Config)
		kind string
		text string
		// The longest wait the answer may ask for. A date is rounded up to
		// a full second, so it can name up to a second more than the mock
		// meant.
		longest time.Duration
	}{
		{"an injected 500", func(c *provider.Config) { c.RetryableRate = 1 }, delivery.Retryable, "500 retryable_error", 0},
		{"an injected 400", func(c *provider.Config) { c.PermanentRate = 1 }, delivery.Permanent, "400 permanent_error", 0},
		{"an injected 429", func(c *provider.Config) { c.ThrottleRate = 1 }, delivery.RateLimited, "429 throttled", 2 * time.Second},
		// A limit of nothing never has room again, and the mock asks for
		// its longest wait.
		{"the limit", func(c *provider.Config) { c.Limit = 0 }, delivery.RateLimited, "429 rate_limited", provider.MaxRetryAfter},
	} {
		for _, form := range []string{provider.RetryAfterSeconds, provider.RetryAfterDate} {
			cfg := quiet()
			cfg.RetryAfter = form
			c.set(&cfg)
			_, client := m.start(cfg)
			got := client.Send(ctx, "fault", hello)
			expect(t, c.what+", Retry-After as "+form, got, c.kind, c.text)
			if got.RetryAfter > c.longest || (c.longest > 0 && got.RetryAfter <= 0) {
				t.Errorf("%s, Retry-After as %s: the wait is %v, want more than nothing and at most %v", c.what, form, got.RetryAfter, c.longest)
			}
		}
	}
	if n := len(m.record("fault")); n != 8 {
		t.Errorf("the record has %d lines for eight refused requests", n)
	}
}

// The provider accepts the message and its answer is lost. The client cannot
// know, and says so. The repeat with the same key is then answered as the
// first call would have been, and the provider has the message once.
func TestAnAnswerTheMockLoses(t *testing.T) {
	ctx := context.Background()
	m := newMock(t)
	losing := quiet()
	losing.LostRate = 1
	_, first := m.start(losing)
	_, second := m.start(quiet())

	got := first.Send(ctx, "k1", hello)
	if got.Kind != delivery.Unknown {
		t.Fatalf("a call whose answer is lost: %+v, want unknown", got)
	}
	expect(t, "the repeat", second.Send(ctx, "k1", hello), delivery.Accepted, "")
	if got := m.record("k1"); !slices.Equal(got, []string{provider.Accepted, provider.Replayed}) {
		t.Errorf("the record of the key is %v, want accepted and then replayed", got)
	}
}
