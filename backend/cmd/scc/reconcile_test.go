package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/provider"
	"github.com/rboner/i-SCC/backend/internal/reconcile"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// What a person reads of a comparison: no more than ten cases of one check,
// and a warning for a second in which the provider got more than it takes.
func TestWhatAReconciliationSays(t *testing.T) {
	var wrong []string
	for i := range 12 {
		wrong = append(wrong, fmt.Sprintf("row %d", i))
	}
	said := describe(1, reconcile.Report{
		Checks:  []reconcile.Check{{What: "a check", Wrong: wrong}, {What: "another"}},
		Busiest: map[string]int{"sms": reconcile.Limit + 1, "email": reconcile.Limit},
	})
	for text, want := range map[string]bool{
		"  WRONG  a check\n": true, "  ok     another\n": true,
		"row 9\n": true, "row 10\n": false, "and 2 more\n": true,
		"for sms: 101 requests, more than the 100 it takes\n": true, "for email: 100 requests\n": true,
	} {
		if strings.Contains(said, text) != want {
			t.Errorf("%q in the report: want %v\n%s", text, want, said)
		}
	}
}

// The comparison with the record of the provider, as the command makes it:
// after a campaign whose first answers were lost, with a login that can only
// read. It waits for a campaign that has not ended, and fails when the two
// do not agree.
func TestReconcile(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	// This provider loses the answer to every message it accepts. The repeat
	// is answered with "replayed", and that answer arrives.
	lossy := httptest.NewServer(provider.New(s.record, provider.Config{Limit: 100, RetryAfter: provider.RetryAfterSeconds, LostRate: 1}))
	t.Cleanup(lossy.Close)
	s.env["PROVIDER_URL"] = lossy.URL
	const password = "it's a \\ test"
	if err := provider.AllowReading(ctx, s.record, "another"); err != nil {
		t.Fatal(err)
	}
	if err := provider.AllowReading(ctx, s.record, password); err != nil {
		t.Fatal(err)
	}
	at := *s.record.Config().ConnConfig
	address := url.URL{Scheme: "postgres", User: url.UserPassword(provider.Reader, password), Host: net.JoinHostPort(at.Host, fmt.Sprint(at.Port)), Path: at.Database, RawQuery: "sslmode=disable"}
	s.env["PROVIDER_RECORD_URL"] = address.String()
	for sql, allowed := range map[string]bool{"select count(*) from requests": true, "delete from requests": false, "select count(*) from controls": false} {
		conn := testdb.Connect(t, s.env["PROVIDER_RECORD_URL"])
		if _, err := conn.Exec(ctx, sql); (err == nil) != allowed {
			t.Errorf("the reader of the record, %q: %v", sql, err)
		}
	}

	campaign := fmt.Sprint(s.approve())
	compare := func() (string, error) {
		var out strings.Builder
		err := run(ctx, []string{"reconcile", campaign}, env(s.env), &out)
		return out.String(), err
	}
	oldEnd, oldSettle := endWait, settleWait
	t.Cleanup(func() { endWait, settleWait = oldEnd, oldSettle })
	endWait, settleWait = 0, 0
	if _, err := compare(); err == nil || !strings.Contains(err.Error(), "still has 2 open messages") {
		t.Errorf("before a worker runs: %v", err)
	}
	endWait, settleWait = oldEnd, oldSettle
	s.work()
	said, err := compare()
	if err != nil || !strings.Contains(said, "planned 2 messages: 2 sent") || strings.Count(said, "  ok ") != 7 || !strings.Contains(said, "for sms: ") {
		t.Errorf("%v\n%s", err, said)
	}

	settleWait = 0
	if _, err := s.conn.Exec(ctx, "update deliveries set body = 'other words'"); err != nil {
		t.Fatal(err)
	}
	if said, err := compare(); err == nil || !strings.Contains(err.Error(), "do not agree") || strings.Count(said, "WRONG") != 1 || strings.Count(said, "with other words") != 2 {
		t.Errorf("%v\n%s", err, said)
	}
	campaign = "999"
	if _, err := compare(); err == nil || !strings.Contains(err.Error(), "no campaign with this number was sent") {
		t.Errorf("a campaign that does not exist: %v", err)
	}
	for _, name := range []string{"PROVIDER_RECORD_URL", "AMQP_URL"} {
		settings := maps.Clone(s.env)
		delete(settings, name)
		if err := run(ctx, []string{"reconcile", "1"}, env(settings), io.Discard); err == nil || !strings.Contains(err.Error(), name+" is not set") {
			t.Errorf("without %s: %v", name, err)
		}
	}
}

// The outbox of a campaign can still hold a dead letter when its last row
// has ended. That is no fault, and the comparison waits for it.
func TestReconcileWaitsForTheOutbox(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	_, served, stop := s.work() // declares the queues
	stop()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	s.env["PROVIDER_RECORD_URL"] = s.record.Config().ConnString()
	campaign := fmt.Sprint(s.approve()) // its messages wait in the outbox
	if _, err := s.conn.Exec(ctx, "update deliveries set state = 'skipped', finished_at = now()"); err != nil {
		t.Fatal(err)
	}
	var waiting int
	if err := s.conn.QueryRow(ctx, "select count(*) from outbox where published_at is null").Scan(&waiting); err != nil || waiting == 0 {
		t.Fatalf("%d messages wait in the outbox: %v", waiting, err)
	}
	published := make(chan error, 1)
	time.AfterFunc(1500*time.Millisecond, func() {
		_, err := s.conn.Exec(ctx, "update outbox set published_at = now()")
		published <- err
	})
	var out strings.Builder
	err := run(ctx, []string{"reconcile", campaign}, env(s.env), &out)
	if failed := <-published; failed != nil {
		t.Fatal(failed)
	}
	if err != nil {
		t.Errorf("%v\n%s", err, out.String())
	}
}

// A second message to somebody who had one, under a key that is no row here:
// what a repeat would do that did not keep its key. Every row is right, and
// the comparison says all the same that the two sides do not agree.
func TestReconcileSeesAMessageOfNobody(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	record := s.record.Config().ConnString()
	s.env["PROVIDER_RECORD_URL"] = record
	campaign := s.approve()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.env["PROVIDER_URL"]+"/v1/messages", strings.NewReader(`{"channel": "sms", "address": "905321110001", "text": "hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Idempotency-Key", "by-hand")
	response, err := http.DefaultClient.Do(request)
	if err != nil || response.StatusCode/100 != 2 {
		t.Fatalf("the message by hand: %v, %v", response, err)
	}
	_ = response.Body.Close()
	s.work()
	// The relay marks a message after the broker has it, so a row can be sent while
	// its message still counts as one that waits.
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var waiting int
		if err := s.conn.QueryRow(ctx, "select count(*) from outbox where published_at is null").Scan(&waiting); err != nil || time.Now().After(deadline) {
			t.Fatalf("%d messages wait in the outbox, %v", waiting, err)
		}
		if waiting == 0 {
			break
		}
	}
	oldSettle := settleWait
	t.Cleanup(func() { settleWait = oldSettle })
	settleWait = 0
	var out strings.Builder
	err = run(ctx, []string{"reconcile", fmt.Sprint(campaign)}, env(s.env), &out)
	if said := out.String(); err == nil || !strings.Contains(err.Error(), "do not agree") || strings.Count(said, "WRONG") != 1 || !strings.Contains(said, `"by-hand" was accepted for an address of the campaign`) || strings.Contains(said, "905321110001") {
		t.Errorf("%v\n%s", err, said)
	}
}
