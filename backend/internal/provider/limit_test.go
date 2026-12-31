package provider

import (
	"bytes"
	"context"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The provider accepts a hundred requests in any second, and the second is
// one that slides: it starts wherever one looks.
func TestTheHundredAndFirstAcceptanceInASecondIsRefused(t *testing.T) {
	h := start(t, quiet())
	h.sendMany("a", 60)
	h.clock.Add(600 * time.Millisecond)
	h.sendMany("b", 40)
	status, header := h.send("c0", sms("hello"))
	if status != http.StatusTooManyRequests {
		t.Fatalf("the 101st request in one second: status %d, want 429", status)
	}
	if got := header.Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After is %q, want 1: the first sixty leave the second in 400 ms", got)
	}
	h.expectRecord("the 101st request in one second", "c0", RateLimited)
	h.expectStatus("an e-mail while the SMS limit is used up", "e0", email("hello"), http.StatusOK)

	// 399 ms later the first sixty are still inside the second.
	h.clock.Add(399 * time.Millisecond)
	h.expectStatus("999 ms after the first sixty", "c1", sms("hello"), http.StatusTooManyRequests)
	// One millisecond more and they are a second old: sixty places are free.
	h.clock.Add(time.Millisecond)
	h.sendMany("d", 60)
	h.expectStatus("the 61st then", "d60", sms("hello"), http.StatusTooManyRequests)
	if got := h.count("select count(*) from accepted_keys where channel = 'sms'"); got != 160 {
		t.Errorf("%d SMS were accepted, want 160", got)
	}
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
	h.expectRecord("the repeat", "same", Replayed)
	h.expectStatus("a new key, when the only request so far was a repeat", "new", m, http.StatusOK)
}

// A request that the limit refuses is looked up once more: its key may have
// been accepted while it was on its way to the limit, and then it is a
// repeat, which is never refused.
func TestARefusalByTheLimitLooksAtTheKeyOnceMore(t *testing.T) {
	cfg := quiet()
	cfg.Limit = 1
	h := start(t, cfg)
	room := h.server.windows[SMS]
	unlock := sync.OnceFunc(room.mu.Unlock)
	room.mu.Lock()
	defer unlock()
	done := make(chan int, 1)
	go func() {
		status, _, _ := h.try("late", sms("hello"))
		done <- status
	}()
	time.Sleep(400 * time.Millisecond) // the request has passed the first lookup and waits for the limit

	// Meanwhile another request with the key is accepted and uses up the limit.
	h.insertKey(h.pool, "late", sms("hello"))
	room.times = append(room.times, h.clock.Now())
	room.newest = h.clock.Now()
	unlock()

	if status := <-done; status != http.StatusOK {
		t.Errorf("status %d, want 200: the key was accepted before the limit refused", status)
	}
	h.expectRecord("the late request", "late", Replayed)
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
	h.expectRecord("a new key in a throttle", "t", Throttled)
	h.control("throttle", SMS, 0)
	cfg.RetryableRate = 0
	h.set(cfg)
	// The clock has not moved: the one place of this second is still free.
	h.expect("a new key in the same second", "b", sms("hello"), http.StatusOK, Accepted)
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
	var log bytes.Buffer
	h.server.log = slog.New(slog.NewTextHandler(&log, nil))
	if _, err := h.pool.Exec(ctx, "alter table requests rename to requests_gone"); err != nil {
		t.Fatal(err)
	}
	if status := h.post("k1", helloSMS); status != http.StatusInternalServerError {
		t.Fatalf("a request while the record cannot be written: status %d, want 500", status)
	}
	if _, err := h.pool.Exec(ctx, "alter table requests_gone rename to requests"); err != nil {
		t.Fatal(err)
	}
	h.expectAccepted("a request whose record could not be written", 0)
	if said := log.String(); !strings.Contains(said, "requests") {
		t.Errorf("the log says %q, want why the request got a 500", said)
	}
	// The clock has not moved: the second is still the same one.
	h.expectStatus("a new key in the same second", "k2", sms("hello"), http.StatusOK)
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

// most is the highest number of moments in any one second.
func most(moments []time.Time) int {
	n := 0
	for _, begin := range moments {
		in := 0
		for _, m := range moments {
			if apart := m.Sub(begin); apart >= 0 && apart < time.Second {
				in++
			}
		}
		n = max(n, in)
	}
	return n
}

// Requests in every order: one is refused when it would be one too many in some
// second, and for no other reason but that it came more than a second late.
func TestTheLimitCountsExactly(t *testing.T) {
	const limit = 5
	r := rand.New(rand.NewPCG(1, 2))
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	w := &window{limit: limit}
	var accepted []time.Time
	refused := 0
	for i := range 3000 {
		now = now.Add(time.Duration(r.IntN(250)) * time.Millisecond)
		arrived := now.Add(-time.Duration(r.IntN(1000)) * time.Millisecond)
		if !w.newest.IsZero() && arrived.Before(w.newest.Add(-time.Second)) {
			continue
		}
		accepted = slices.DeleteFunc(accepted, func(m time.Time) bool { return m.Before(arrived.Add(-3 * time.Second)) })
		fits := most(append(slices.Clone(accepted), arrived)) <= limit
		ok, wait := w.take(arrived)
		if ok != fits {
			t.Fatalf("request %d: taken %v, want %v", i, ok, fits)
		}
		if ok {
			accepted = append(accepted, arrived)
			continue
		}
		refused++
		if later := arrived.Add(wait); most(append(slices.Clone(accepted), later)) > limit {
			t.Fatalf("request %d: there is no room after the wait of %v", i, wait)
		}
	}
	if refused < 100 {
		t.Errorf("only %d requests were refused, so this shows little", refused)
	}
}

// The sender makes 85 calls a second. A database of the mock that is slow lets
// them get here late and in another order, and that is no reason for a 429,
// which would pause the channel.
func TestALateRequestIsNotRefusedForThat(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	t0 := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	type call struct{ arrived, here time.Time }
	calls := make([]call, 85*20)
	for i := range calls {
		arrived := t0.Add(time.Duration(i) * time.Second / 85)
		calls[i] = call{arrived, arrived.Add(time.Duration(r.IntN(900)) * time.Millisecond)}
	}
	slices.SortFunc(calls, func(a, b call) int { return a.here.Compare(b.here) })
	w := &window{limit: 100}
	for _, c := range calls {
		if ok, _ := w.take(c.arrived); !ok {
			t.Fatalf("a request that arrived %v after the first was refused, at 85 a second", c.arrived.Sub(t0))
		}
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

// A limit of nothing never has room, so the longest wait there is is asked for.
func TestALimitOfNothing(t *testing.T) {
	w := &window{limit: 0}
	if ok, wait := w.take(time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)); ok || wait != MaxRetryAfter {
		t.Errorf("taken %v, wait %v", ok, wait)
	}
}
