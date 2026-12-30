package provider

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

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
	h.sendMany("k", 80)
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
	h.expectRecord("the lost answer", "k", Accepted)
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
	h.expectRecord("a repeat with the dice at lost", "same", Replayed)
	if status := h.overlap("other", sms("the other text"), m); status != http.StatusUnprocessableEntity {
		t.Errorf("a conflict with the dice at lost: status %d, want 422", status)
	}
	if n := h.count("select count(*) from requests where lost_response"); n != 0 {
		t.Errorf("%d lines of the record say that an answer was lost, and nothing was accepted", n)
	}
}

// answered is a moment within a second, so that rounding can be seen.
var answered = time.Date(2026, 12, 30, 9, 0, 0, 250_000_000, time.UTC)

func TestRetryAfterInSeconds(t *testing.T) {
	server := New(nil, Config{RetryAfter: RetryAfterSeconds})
	for wait, want := range map[time.Duration]string{
		100 * time.Millisecond:  "1",
		time.Second:             "1",
		1001 * time.Millisecond: "2",
		30 * time.Second:        "30",
		time.Hour:               "60",
	} {
		if got := server.retryAfter(answered, wait); got != want {
			t.Errorf("a wait of %v: %q, want %q", wait, got, want)
		}
	}
}

// A date is rounded up to a full second, so it has not passed on arrival, but
// never past the longest wait: an hour becomes 59.75 seconds here.
func TestRetryAfterAsADate(t *testing.T) {
	server := New(nil, Config{RetryAfter: RetryAfterDate})
	for wait, want := range map[time.Duration]time.Time{
		30 * time.Second:         time.Date(2026, 12, 30, 9, 0, 31, 0, time.UTC),
		29750 * time.Millisecond: time.Date(2026, 12, 30, 9, 0, 30, 0, time.UTC),
		100 * time.Millisecond:   time.Date(2026, 12, 30, 9, 0, 2, 0, time.UTC),
		time.Hour:                time.Date(2026, 12, 30, 9, 1, 0, 0, time.UTC),
	} {
		text := server.retryAfter(answered, wait)
		if got, err := http.ParseTime(text); err != nil || !got.Equal(want) {
			t.Errorf("a wait of %v: %q, %v; want %v", wait, text, err, want)
		}
	}
}

func TestRetryAfterMixedTakesTurns(t *testing.T) {
	server := New(nil, Config{RetryAfter: RetryAfterMixed})
	first, second := server.retryAfter(answered, 5*time.Second), server.retryAfter(answered, 5*time.Second)
	_, firstIsNoDate := http.ParseTime(first)
	_, secondIsNoDate := http.ParseTime(second)
	if (firstIsNoDate == nil) == (secondIsNoDate == nil) {
		t.Errorf("mixed gave %q and then %q; want one number and one date", first, second)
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

// The wait is counted from the arrival, so the time the answer took is over
// already when the sender reads it.
func TestTheWaitIsLessByTheTimeOfTheAnswer(t *testing.T) {
	cfg := quiet()
	cfg.SlowRate, cfg.SlowDelay = 1, 5500*time.Millisecond
	h := start(t, cfg)
	h.sleeps(h.clock.Add)
	h.control("throttle", SMS, 30)
	if _, header := h.send("k", sms("hello")); header.Get("Retry-After") != "25" {
		t.Errorf("a throttle of 30 seconds and an answer after 5.5: Retry-After %q, want 25", header.Get("Retry-After"))
	}
}
