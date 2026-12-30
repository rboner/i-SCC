package provider

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Of several requests that arrive together with one key, exactly one is
// accepted. The others get the same answer and are recorded as repeats.
func TestRequestsWithOneKeyAtTheSameMoment(t *testing.T) {
	h := start(t, quiet())
	const together = 12
	statuses := make([]int, together)
	errs := make([]error, together)
	begin := make(chan struct{})
	var done sync.WaitGroup
	for i := range together {
		done.Go(func() {
			<-begin
			statuses[i], _, errs[i] = h.try("same", sms("hello"))
		})
	}
	close(begin)
	done.Wait()
	for i := range together {
		if errs[i] != nil || statuses[i] != http.StatusOK {
			t.Errorf("request %d: status %d, %v", i, statuses[i], errs[i])
		}
	}
	want := append([]string{Accepted}, slices.Repeat([]string{Replayed}, together-1)...)
	record := h.record("same")
	slices.Sort(record)
	if !slices.Equal(record, want) {
		t.Errorf("the record is %v, want one accepted and %d replayed lines", record, together-1)
	}
	h.expectAccepted("requests with one key", 1)
}

func TestTheSameKeyWithOtherContentIsAConflict(t *testing.T) {
	h := start(t, quiet())
	mail := email("hello")
	mail.Subject = "Offer"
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
	h.expectRecord("the conflict", "same", Conflict)
	h.expectStatus("a new key, since a conflict is no acceptance", "new", sms("hello"), http.StatusOK)
}

// A key that was accepted before is answered before the limit, a throttle
// and the injected faults are looked at.
func TestAKnownKeyComesBeforeTheLimitAndAThrottle(t *testing.T) {
	h := start(t, quiet())
	h.sendMany("k", 100)
	h.expect("a new key with the limit used up", "new", sms("hello"), http.StatusTooManyRequests, RateLimited)
	h.expect("a known key with the limit used up", "k7", sms("hello"), http.StatusOK, Accepted, Replayed)

	h.clock.Add(2 * time.Second)
	h.control("throttle", "", 30)
	status, header := h.send("new", sms("hello"))
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "30" {
		t.Errorf("a new key in a throttle of 30 seconds: status %d, Retry-After %q", status, header.Get("Retry-After"))
	}
	h.expectRecord("a new key in a throttle", "new", RateLimited, Throttled)
	h.expect("a known key in the throttle", "k7", sms("hello"), http.StatusOK, Accepted, Replayed, Replayed)
	// A throttle is for both channels when the command names none.
	h.expectStatus("an e-mail in a throttle of both channels", "mail", email("hello"), http.StatusTooManyRequests)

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
		h.expectAccepted(c.name, 0)
		h.set(quiet())
		h.expect(c.name+", and then the same key again", "k", sms("hello"), http.StatusOK, c.result, Accepted)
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
	h.expectAccepted("a key that is too long", 0)
	// The longest key that is taken.
	h.expect("a key of exactly the limit", strings.Repeat("k", MaxKey), sms("hello"), http.StatusOK, Accepted)
	h.expectStatus("a key one byte over the limit", strings.Repeat("k", MaxKey+1), sms("hello"), http.StatusBadRequest)
	// In an outage the provider is closed, also for such a key.
	h.control("outage", SMS, 60)
	if status, _, err := h.try("o"+long, sms("hello")); err != nil || status != http.StatusServiceUnavailable {
		t.Errorf("a key that is too long in an outage: status %d, %v; want 503", status, err)
	}
}
