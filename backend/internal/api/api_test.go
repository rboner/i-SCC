package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/api"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// bench is the API on a migrated database with two customers of one city,
// both with a phone and an e-mail address and consent for both.
type bench struct {
	t      *testing.T
	url    string
	db     *pgxpool.Pool
	broken atomic.Bool // what /readyz is told
	log    *strings.Builder
}

func start(t *testing.T) *bench {
	t.Helper()
	ctx := context.Background()
	database := testdb.New(t)
	if err := store.Migrate(ctx, testdb.Connect(t, database)); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	b := &bench{t: t, db: pool, log: &strings.Builder{}}
	city := catalog.Cities[0]
	for _, sql := range []string{
		`insert into customers (id, first_name, last_name, birth_date, language, loyalty_tier, city, phone, email) values
		   (1, 'Ayşe', 'A', '1990-01-01', 'tr', 'standard', '` + city + `', '905321110001', 'a@example.com'),
		   (2, 'Can',  'C', '1990-01-01', 'tr', 'standard', '` + city + `', '905321110002', 'c@example.com')`,
		`insert into channel_consents (channel, address, allowed) values
		   ('sms', '905321110001', true), ('sms', '905321110002', true), ('email', 'a@example.com', true), ('email', 'c@example.com', true)`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	ready := func(context.Context) error {
		if b.broken.Load() {
			return errors.New("the broker: no answer")
		}
		return nil
	}
	web := httptest.NewServer(api.New(pool, ready, slog.New(slog.NewTextHandler(b.log, nil))))
	t.Cleanup(web.Close)
	b.url = web.URL
	return b
}

// call makes a request and returns the status and the body of the answer,
// which is always JSON.
func (b *bench) call(method, path, body string) (int, map[string]any) {
	b.t.Helper()
	request, err := http.NewRequest(method, b.url+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	var answer map[string]any
	if len(raw) > 0 && response.Header.Get("Content-Type") == "application/json" {
		if err := json.Unmarshal(raw, &answer); err != nil {
			b.t.Fatalf("%s %s: the answer is not JSON: %q", method, path, raw)
		}
	}
	return response.StatusCode, answer
}

func (b *bench) expect(what, method, path, body string, status int) map[string]any {
	b.t.Helper()
	got, answer := b.call(method, path, body)
	if got != status {
		b.t.Errorf("%s: %s %s answered %d with %v, want %d", what, method, path, got, answer, status)
	}
	return answer
}

const (
	rule     = `{"scope": "filtered", "rule": {"match": "all", "conditions": [{"id": "c1", "type": "attribute", "field": "city", "operator": "in", "values": ["İstanbul"]}]}, "channels": ["sms", "email"]}`
	smsText  = `{"body": "Merhaba {{first_name}}"}`
	mailText = `{"subject": "Size özel", "body": "Merhaba {{first_name}}"}`
)

// The bare flow, as a browser would drive it: a brief, the rule of the
// audience, a text for each channel, the approval, and then the state of the
// campaign with a row for everybody.
func TestFromABriefToAnApprovedCampaign(t *testing.T) {
	b := start(t)
	created := b.expect("a campaign", "POST", "/api/campaigns", `{"brief": "İstanbul'daki müşterilere indirim"}`, http.StatusCreated)
	if created["id"] != float64(1) {
		t.Fatalf("the new campaign: %v", created)
	}
	draft := b.expect("the draft", "GET", "/api/campaigns/1", "", http.StatusOK)
	if draft["status"] != "draft" || draft["rule"] != "" || draft["brief"] != "İstanbul'daki müşterilere indirim" {
		t.Errorf("the draft: %v", draft)
	}

	set := b.expect("the rule", "PUT", "/api/campaigns/1/segment", rule, http.StatusOK)
	if sentence, _ := set["rule"].(string); !strings.Contains(sentence, "İstanbul") || set["version"] != float64(1) {
		t.Errorf("the rule: %v", set)
	}
	b.expect("the SMS", "PUT", "/api/campaigns/1/content/sms", smsText, http.StatusOK)
	b.expect("the e-mail", "PUT", "/api/campaigns/1/content/email", mailText, http.StatusOK)

	approval := b.expect("the approval", "POST", "/api/campaigns/1/approve", `{}`, http.StatusOK)
	channels, _ := approval["channels"].(map[string]any)
	sms, _ := channels["sms"].(map[string]any)
	if approval["already"] != false || sms["matched"] != float64(2) || sms["sending"] != float64(2) {
		t.Errorf("the approval: %v", approval)
	}
	again := b.expect("the second click", "POST", "/api/campaigns/1/approve", `{}`, http.StatusOK)
	if again["already"] != true {
		t.Errorf("the second approval: %v", again)
	}

	sending := b.expect("the campaign", "GET", "/api/campaigns/1", "", http.StatusOK)
	deliveries, _ := sending["deliveries"].(map[string]any)
	queued, _ := deliveries["email"].(map[string]any)
	if sending["status"] != "sending" || queued["queued"] != float64(2) {
		t.Errorf("the campaign after its approval: %v", sending)
	}
	// Approved: nothing of it changes any more.
	b.expect("a rule for an approved campaign", "PUT", "/api/campaigns/1/segment", rule, http.StatusConflict)
	b.expect("a text for an approved campaign", "PUT", "/api/campaigns/1/content/sms", smsText, http.StatusConflict)
	if said := b.log.String(); said != "" {
		t.Errorf("requests without a fault of the server were logged: %q", said)
	}
}

// What a caller got wrong is answered in words and with a status that says
// whose fault it is, and changes nothing.
func TestWhatTheAPIRefuses(t *testing.T) {
	b := start(t)
	b.expect("a campaign", "POST", "/api/campaigns", `{"brief": "a brief"}`, http.StatusCreated)
	for _, c := range []struct {
		what, method, path, body string
		status                   int
	}{
		{"a body that is not JSON", "POST", "/api/campaigns", `brief`, http.StatusBadRequest},
		{"a field nobody knows", "POST", "/api/campaigns", `{"brief": "a", "send": true}`, http.StatusBadRequest},
		{"two values in one body", "POST", "/api/campaigns", `{"brief": "a"} {"brief": "b"}`, http.StatusBadRequest},
		{"no body", "POST", "/api/campaigns/1/approve", ``, http.StatusBadRequest},
		{"a body that is too long", "POST", "/api/campaigns", `{"brief": "` + strings.Repeat("a", api.MaxBody) + `"}`, http.StatusBadRequest},
		{"no brief", "POST", "/api/campaigns", `{"brief": " "}`, http.StatusUnprocessableEntity},
		{"a campaign that does not exist", "GET", "/api/campaigns/999", ``, http.StatusNotFound},
		{"an id that is none", "GET", "/api/campaigns/first", ``, http.StatusNotFound},
		{"an id below one", "PUT", "/api/campaigns/0/segment", rule, http.StatusNotFound},
		{"a rule for a campaign that does not exist", "PUT", "/api/campaigns/999/segment", rule, http.StatusNotFound},
		{"a rule the language does not have", "PUT", "/api/campaigns/1/segment", `{"scope": "filtered", "rule": {"match": "all", "conditions": [{"id": "c1", "type": "attribute", "field": "city", "operator": "in", "values": ["Atlantis"]}]}, "channels": ["sms"]}`, http.StatusUnprocessableEntity},
		{"a rule without a channel", "PUT", "/api/campaigns/1/segment", `{"scope": "everyone", "channels": []}`, http.StatusUnprocessableEntity},
		{"a text before there is an audience", "PUT", "/api/campaigns/1/content/sms", smsText, http.StatusUnprocessableEntity},
		{"an approval before there is an audience", "POST", "/api/campaigns/1/approve", `{}`, http.StatusUnprocessableEntity},
		{"a way the path does not have", "DELETE", "/api/campaigns/1", ``, http.StatusMethodNotAllowed},
		{"a path that is none", "GET", "/api/customers", ``, http.StatusNotFound},
	} {
		answer := b.expect(c.what, c.method, c.path, c.body, c.status)
		if c.status == http.StatusUnprocessableEntity {
			if problems, _ := answer["problems"].([]any); len(problems) == 0 {
				t.Errorf("%s: the answer does not say what is wrong: %v", c.what, answer)
			}
		}
	}

	// Every customer, and an audience that nobody is in.
	b.expect("everyone", "PUT", "/api/campaigns/1/segment", `{"scope": "everyone", "channels": ["sms"]}`, http.StatusOK)
	b.expect("the SMS", "PUT", "/api/campaigns/1/content/sms", smsText, http.StatusOK)
	b.expect("every customer, without the word for it", "POST", "/api/campaigns/1/approve", `{}`, http.StatusUnprocessableEntity)
	if _, err := b.db.Exec(context.Background(), "update channel_consents set allowed = false"); err != nil {
		t.Fatal(err)
	}
	b.expect("nobody to write to", "POST", "/api/campaigns/1/approve", `{"everyone": true}`, http.StatusUnprocessableEntity)

	var left int
	if err := b.db.QueryRow(context.Background(), "select (select count(*) from campaigns) - 1 + (select count(*) from deliveries) + (select count(*) from outbox)").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("the refused requests left %d campaigns, rows or messages behind", left)
	}
}

// A fault of the server is a 500 that says nothing about the inside, and a
// line in the log that does.
func TestAFaultOfTheServerIsLoggedAndNotTold(t *testing.T) {
	b := start(t)
	if _, err := b.db.Exec(context.Background(), "alter table campaigns rename to campaigns_gone"); err != nil {
		t.Fatal(err)
	}
	answer := b.expect("a campaign while its table is gone", "POST", "/api/campaigns", `{"brief": "a brief"}`, http.StatusInternalServerError)
	if told, _ := answer["error"].(string); strings.Contains(told, "campaigns") || told == "" {
		t.Errorf("the answer tells the caller about the inside: %v", answer)
	}
	if said := b.log.String(); !strings.Contains(said, "campaigns") || !strings.Contains(said, "/api/campaigns") {
		t.Errorf("the log does not say what failed: %q", said)
	}
}

// /healthz says that the process is up, whatever else is wrong. /readyz says
// whether it should get requests.
func TestHealthAndReadiness(t *testing.T) {
	b := start(t)
	b.expect("ready", "GET", "/readyz", "", http.StatusOK)
	b.broken.Store(true)
	answer := b.expect("not ready", "GET", "/readyz", "", http.StatusServiceUnavailable)
	if told, _ := answer["error"].(string); !strings.Contains(told, "the broker") {
		t.Errorf("the answer does not say what is missing: %v", answer)
	}
	b.expect("up, although not ready", "GET", "/healthz", "", http.StatusOK)
}
