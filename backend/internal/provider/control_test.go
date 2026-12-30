package provider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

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
	h.expect("an e-mail in the SMS outage", "e", email("hello"), http.StatusOK, Accepted)

	h.clock.Add(179 * time.Second)
	h.expect("one second before the end", "k", sms("hello"), http.StatusServiceUnavailable, Accepted, Outage, Outage)
	h.clock.Add(time.Second)
	h.expect("after the outage", "k", sms("hello"), http.StatusOK, Accepted, Outage, Outage, Replayed)
	h.expect("the new key after the outage", "n", sms("hello"), http.StatusOK, Outage, Accepted)
}

// An outage comes before everything else, also before the question whether
// the rest of the request can be read.
func TestAnOutageComesBeforeARequestThatCannotBeRead(t *testing.T) {
	h := start(t, quiet())
	h.control("outage", SMS, 60)
	h.expectStatus("an SMS without a key", "", sms("hello"), http.StatusServiceUnavailable)
	h.expectStatus("an SMS without a text", "k", sms(""), http.StatusServiceUnavailable)
	// One field of the wrong kind does not hide the channel.
	if status := h.post("k3", `{"channel": "sms", "address": "905321110001", "text": 5}`); status != http.StatusServiceUnavailable {
		t.Errorf("an SMS with a number as its text in the outage: status %d, want 503", status)
	}
	// Without a channel nobody knows which outage it would be.
	h.expectStatus("a message without a channel", "k2", message{Address: "905321110001", Text: "hello"}, http.StatusBadRequest)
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
	restarted.expectStatus("an SMS after the restart", "k", sms("hello"), http.StatusServiceUnavailable)
	restarted.expectStatus("an e-mail after the restart", "m", email("hello"), http.StatusTooManyRequests)
	// Zero seconds switch it off.
	restarted.control("outage", SMS, 0)
	restarted.expectStatus("an SMS after the outage was switched off", "k", sms("hello"), http.StatusOK)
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
	h.expectStatus("a message in an outage of a day", "k", sms("hello"), http.StatusServiceUnavailable)
}

// Switching off what is not on must not look like an outage to a request
// that is on its way: one that arrived a moment before the command, and
// whose body the provider is still reading.
func TestSwitchingOffIsNoOutageForARequestOnItsWay(t *testing.T) {
	for _, what := range []string{"outage", "throttle"} {
		h := start(t, quiet())
		status := h.whileTheBodyIsOnItsWay("k", helloSMS, func() {
			h.clock.Add(time.Millisecond)
			h.control(what, SMS, 0)
		})
		if status != http.StatusOK {
			t.Errorf("a request that arrived before \"%s 0\": status %d, want 200", what, status)
		}
		h.expectRecord(what+" 0", "k", Accepted)
		// What is off is stored as off, for a provider that starts again.
		if n := h.count("select count(*) from controls where channel = 'sms' and " + what + "_until is null"); n != 1 {
			t.Errorf("\"%s 0\" left a moment in the table", what)
		}
	}
}

// whileTheBodyIsOnItsWay does something between the arrival of a request and
// that of its body, and returns the status of the answer.
func (h *harness) whileTheBodyIsOnItsWay(key, body string, do func()) int {
	h.t.Helper()
	reader, writer := io.Pipe()
	request := h.request(context.Background(), key, reader)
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
	do()
	if _, err := writer.Write([]byte(body)); err != nil {
		h.t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		h.t.Fatal(err)
	}
	got := <-done
	if got.err != nil {
		h.t.Fatal(got.err)
	}
	return got.status
}
