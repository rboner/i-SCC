package provider

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The record is what the sending code is checked against, so each column has to
// say what came in and what was answered: in a line that the accepting writes,
// and in one that a refusal writes.
func TestALineOfTheRecord(t *testing.T) {
	h := start(t, quiet())
	h.expectStatus("an SMS", "s", sms("hello"), http.StatusOK)
	h.control("throttle", Email, 60)
	h.expectStatus("an e-mail in a throttle", "m", email("hello"), http.StatusTooManyRequests)
	type line struct {
		Key, Channel, Address, Result string
		Status                        int
		LostResponse                  bool
	}
	rows, err := h.pool.Query(context.Background(), "select key, channel, address, result, status, lost_response from requests order by id")
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[line])
	if err != nil {
		t.Fatal(err)
	}
	want := []line{
		{"s", SMS, sms("").Address, Accepted, http.StatusOK, false},
		{"m", Email, email("").Address, Throttled, http.StatusTooManyRequests, false},
	}
	if !slices.Equal(got, want) {
		t.Errorf("the record has %+v, want %+v", got, want)
	}
}

// The time in the record is the moment a request arrived, and not the moment
// of the answer.
func TestTheRecordHasTheMomentOfTheArrival(t *testing.T) {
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
}

// A body can take its time. The request has arrived when it begins, and that is
// the moment for the record and for the limit.
func TestTheArrivalIsBeforeTheBody(t *testing.T) {
	h := start(t, quiet())
	arrived := h.clock.Now()
	h.whileTheBodyIsOnItsWay("k", helloSMS, func() { h.clock.Add(time.Second) })
	var at time.Time
	if err := h.pool.QueryRow(context.Background(), "select arrived_at from requests where key = 'k'").Scan(&at); err != nil {
		t.Fatal(err)
	}
	if !at.Equal(arrived) {
		t.Errorf("the record says %v, the request arrived at %v", at, arrived)
	}
}

// Every request is in the record, also one the provider cannot read.
func TestTheRecordHasWhatCannotBeRead(t *testing.T) {
	h := start(t, quiet())
	unreadable := []struct {
		name string
		key  string
		m    message
	}{
		{"no key", "", sms("hello")},
		{"no text", "x1", sms("")},
		{"no address", "x2", message{Channel: SMS, Text: "hello"}},
		{"an e-mail without a subject", "x2b", message{Channel: Email, Address: "one@example.com", Text: "hello"}},
		{"a channel that does not exist", "x3", message{Channel: "push", Address: "905321110001", Text: "hello"}},
		// What PostgreSQL cannot store as text. The record still gets its line.
		{"a NUL in the address", "x4", message{Channel: SMS, Address: "9053\x00", Text: "hello"}},
		{"a NUL as the channel", "x5", message{Channel: "\x00", Address: "905321110001", Text: "hello"}},
		{"a NUL in the text", "x6", sms("hel\x00lo")},
		{"a key that is not text", "x7\xff", sms("hello")},
	}
	for _, u := range unreadable {
		h.expectStatus(u.name, u.key, u.m, http.StatusBadRequest)
	}
	if got := h.count("select count(*) from requests where result = 'permanent_error' and status = 400"); got != len(unreadable) {
		t.Errorf("the record has %d lines for requests it could not read, want %d", got, len(unreadable))
	}
	h.expectAccepted("requests that cannot be read", 0)
}

// A sender that gives up while the provider is still busy is in the record
// all the same.
func TestARequestIsRecordedWhenTheSenderGivesUp(t *testing.T) {
	cfg := quiet()
	cfg.DelayMin, cfg.DelayMax = time.Millisecond, time.Millisecond
	h := start(t, cfg)
	h.expect("the first", "k", sms("hello"), http.StatusOK, Accepted)
	h.sleeps(func(time.Duration) { time.Sleep(400 * time.Millisecond) })
	h.giveUp(100*time.Millisecond, "k", sms("hello"))
	time.Sleep(700 * time.Millisecond)
	h.expectRecord("a sender that gave up", "k", Accepted, Replayed)
}

// The sender gives up while the provider waits for its database. The request
// goes on and is recorded: the provider does not work with the sender's
// patience.
func TestARequestIsRecordedWhenTheSenderGivesUpDuringTheDatabase(t *testing.T) {
	h := start(t, quiet())
	// The insert of the request has to wait for the row of another one.
	commit := h.hold("k", sms("hello"))
	h.giveUp(150*time.Millisecond, "k", sms("hello"))
	time.Sleep(200 * time.Millisecond)
	commit()
	for deadline := time.Now().Add(3 * time.Second); len(h.record("k")) == 0 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	h.expectRecord("a sender that gave up during the insert", "k", Replayed)
}
