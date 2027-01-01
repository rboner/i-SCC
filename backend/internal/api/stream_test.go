package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/mockclaude"
)

// happened is one event of a stream.
type happened struct {
	kind string
	data map[string]any
}

// listen asks for a text and reads its events, until stop says so or the
// stream ends.
func (b *bench) listen(ctx context.Context, path string, stop func(happened) bool) (int, []happened) {
	b.t.Helper()
	request, err := http.NewRequestWithContext(ctx, "POST", b.url+path, http.NoBody)
	if err != nil {
		b.t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, nil
	}
	if kind := response.Header.Get("Content-Type"); kind != "text/event-stream" {
		b.t.Errorf("the stream is %q", kind)
	}
	var all []happened
	lines := bufio.NewScanner(response.Body)
	var kind string
	for lines.Scan() {
		if name, ok := strings.CutPrefix(lines.Text(), "event: "); ok {
			kind = name
		}
		if raw, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
			e := happened{kind: kind}
			if err := json.Unmarshal([]byte(raw), &e.data); err != nil {
				b.t.Fatalf("an event that is not JSON: %q", raw)
			}
			all = append(all, e)
			if stop(e) {
				break
			}
		}
	}
	return response.StatusCode, all
}

func never(happened) bool { return false }

// shown puts the letters of a field together as a page would show them.
func shown(events []happened, field string) string {
	out := ""
	for _, e := range events {
		switch {
		case e.kind == "repair":
			out = ""
		case e.kind == "delta" && e.data["field"] == field:
			out += e.data["text"].(string)
		}
	}
	return out
}

func (b *bench) ready(brief string) {
	b.t.Helper()
	b.expect("a campaign", "POST", "/api/campaigns", `{"brief": "`+brief+`"}`, http.StatusCreated)
	if reading := b.expect("the brief is read", "POST", "/api/campaigns/1/audience", `{}`, http.StatusOK); reading["outcome"] != "ready" {
		b.t.Fatalf("the reading: %v", reading)
	}
}

// A text arrives while it is written: letters, then the text as it was stored.
func TestATextIsStreamed(t *testing.T) {
	b := start(t)
	b.ready("İstanbul'daki müşterilere %10 indirim, kod SES10.")
	for _, channel := range []string{"sms", "email"} {
		status, events := b.listen(context.Background(), "/api/campaigns/1/content/"+channel+"/generate", never)
		if status != http.StatusOK || len(events) < 4 {
			t.Fatalf("%s: status %d, %v", channel, status, events)
		}
		last := events[len(events)-1]
		if last.kind != "final" || last.data["outcome"] != "ready" || last.data["current"] != true || last.data["body"] != shown(events, "body") || last.data["subject"] != shown(events, "subject") || !strings.Contains(shown(events, "body"), "SES10") {
			t.Errorf("%s: shown %q and %q, last %v", channel, shown(events, "subject"), shown(events, "body"), last)
		}
	}
	b.expect("the approval", "POST", "/api/campaigns/1/approve", b.reviewed(`{}`), http.StatusOK)
	if said := b.log.String(); said != "" {
		t.Errorf("logged: %q", said)
	}
}

// A text that is too long is written again, and the page is told why.
func TestARepairIsStreamed(t *testing.T) {
	b := start(t)
	b.ready("İstanbul'daki müşterilere %10 indirim. mock:uzun")
	_, events := b.listen(context.Background(), "/api/campaigns/1/content/sms/generate", never)
	repairs := 0
	for _, e := range events {
		if e.kind == "repair" {
			repairs++
			if reasons, _ := e.data["reasons"].([]any); len(reasons) != 1 || !strings.Contains(reasons[0].(string), "160") {
				t.Errorf("the repair: %v", e.data)
			}
		}
	}
	if last := events[len(events)-1]; repairs != 1 || last.data["outcome"] != "ready" || last.data["body"] != shown(events, "body") {
		t.Errorf("%d repairs, and then %v", repairs, last)
	}
	b.expect("another brief", "PUT", "/api/campaigns/1/brief", `{"brief": "İstanbul'daki müşterilere mock:hepuzun"}`, http.StatusOK)
	b.expect("it is read", "POST", "/api/campaigns/1/audience", `{}`, http.StatusOK)
	_, events = b.listen(context.Background(), "/api/campaigns/1/content/sms/generate", never)
	if last := events[len(events)-1]; last.kind != "final" || last.data["outcome"] != "faulty" || last.data["current"] != false || len(last.data["problems"].([]any)) != 1 {
		t.Errorf("too long twice: %v", last)
	}
}

// The page is closed in the middle. The text is written to its end, and is
// there when the page is loaded again. Meanwhile there is no second one.
func TestAPageThatIsClosedDoesNotStopTheText(t *testing.T) {
	b := start(t)
	b.ready("İstanbul'daki müşterilere %10 indirim, kod SES10.")
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	_, events := b.listen(ctx, "/api/campaigns/1/content/sms/generate", func(happened) bool { return true })
	if len(events) != 1 || events[0].kind != "delta" {
		t.Fatalf("the first event: %v", events)
	}
	b.code(b.expect("a second text at the same time", "POST", "/api/campaigns/1/content/sms/generate", "", http.StatusConflict), "writing")
	if status, _ := b.listen(context.Background(), "/api/campaigns/1/content/sms/generate", never); status != http.StatusConflict {
		t.Errorf("a second text while the first is written: status %d, want 409", status)
	}
	leave()
	var text map[string]any
	for range 100 {
		status := b.expect("the campaign", "GET", "/api/campaigns/1", "", http.StatusOK)
		texts, _ := status["texts"].(map[string]any)
		sms, _ := texts["sms"].(map[string]any)
		if text, _ = sms["current"].(map[string]any); text != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if text == nil || !strings.Contains(text["body"].(string), "SES10") {
		t.Errorf("the text after the page was closed: %v", text)
	}
}

// What stops a text before it begins has a status. What stops it afterwards
// is in its last event, without a word about the inside.
func TestATextThatIsNotWritten(t *testing.T) {
	b := start(t)
	b.expect("a campaign", "POST", "/api/campaigns", `{"brief": "İstanbul'daki podcast dinleyen müşterilere mock:mesgul"}`, http.StatusCreated)
	for path, want := range map[string]int{
		"/api/campaigns/1/content/sms/generate":   http.StatusUnprocessableEntity,
		"/api/campaigns/1/content/push/generate":  http.StatusUnprocessableEntity,
		"/api/campaigns/999/content/sms/generate": http.StatusNotFound,
	} {
		if status, _ := b.listen(context.Background(), path, never); status != want {
			t.Errorf("%s: status %d, want %d", path, status, want)
		}
	}
	b.expect("a rule by hand", "PUT", "/api/campaigns/1/segment", strings.TrimSuffix(rule, "}")+`, "offer": {"discount": "mock:mesgul", "code": "", "ends": ""}}`, http.StatusOK)
	_, events := b.listen(context.Background(), "/api/campaigns/1/content/sms/generate", never)
	if len(events) == 0 {
		t.Fatal("no event at all")
	}
	last := events[len(events)-1]
	if last.kind != "final" || last.data["outcome"] != "failed" || last.data["reason"] == "" || strings.Contains(fmt.Sprint(last.data), "529") {
		t.Errorf("a model with no room: %v", last)
	}
	if said := b.log.String(); !strings.Contains(said, "529") {
		t.Errorf("the log does not say why: %q", said)
	}
}

// The text breaks a rule, and its correction cannot be asked for. The page has
// that text, so it is not told that none could be written.
func TestATextWhoseCorrectionCannotBeAskedFor(t *testing.T) {
	b := startWith(t, func(r mockclaude.Request) mockclaude.Reply {
		if strings.Contains(r.User, "Write it again") {
			return mockclaude.Reply{Status: http.StatusUnauthorized}
		}
		return mockclaude.Marketing(r)
	})
	b.ready("İstanbul'daki müşterilere %10 indirim. mock:uzun")
	_, events := b.listen(context.Background(), "/api/campaigns/1/content/sms/generate", never)
	if len(events) == 0 {
		t.Fatal("no event at all")
	}
	last := events[len(events)-1]
	reason, _ := last.data["reason"].(string)
	if body, _ := last.data["body"].(string); last.kind != "final" || last.data["outcome"] != "faulty" || body == "" || !strings.Contains(reason, "correction") || strings.Contains(reason, "401") {
		t.Errorf("a correction that cannot be asked for: %v", last)
	}
	if said := b.log.String(); !strings.Contains(said, "401") {
		t.Errorf("the log does not say why: %q", said)
	}
}

// deaf is a page whose connection takes nothing: a write to it fails once
// its time is over. One without a time would never end; it fails here all the
// same, and is counted.
type deaf struct {
	header          http.Header
	writes, endless int
	until           time.Time
}

func (d *deaf) Header() http.Header { return d.header }

func (d *deaf) WriteHeader(int) {}

func (d *deaf) FlushError() error { return errors.New("i/o timeout") }

func (d *deaf) SetWriteDeadline(t time.Time) error { d.until = t; return nil }

func (d *deaf) Write([]byte) (int, error) {
	d.writes++
	if left := time.Until(d.until); left <= 0 || left > 10*time.Second {
		d.endless++
	}
	return 0, errors.New("i/o timeout")
}

// A page that does not read is given up after one write, and the text is
// written to its end.
func TestAPageThatDoesNotReadIsGivenUp(t *testing.T) {
	b := start(t)
	b.ready("İstanbul'daki müşterilere %10 indirim, kod SES10.")
	page := &deaf{header: http.Header{}}
	b.handler.ServeHTTP(page, httptest.NewRequest("POST", "http://localhost/api/campaigns/1/content/sms/generate", http.NoBody))
	if page.writes != 1 || page.endless != 0 {
		t.Errorf("the page was written to %d times, want once, and %d times without a limit", page.writes, page.endless)
	}
	status := b.expect("the campaign", "GET", "/api/campaigns/1", "", http.StatusOK)
	texts, _ := status["texts"].(map[string]any)
	if sms, _ := texts["sms"].(map[string]any); sms["current"] == nil {
		t.Errorf("the text: %v", texts)
	}
}
