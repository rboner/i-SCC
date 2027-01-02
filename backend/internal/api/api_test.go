package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/api"
	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/mockclaude"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// bench is the API on a migrated database with two customers of one city,
// both with a phone and an e-mail address and consent for both, and one of
// another city whom nobody can reach.
type bench struct {
	t      *testing.T
	url    string
	db     *pgxpool.Pool
	broken atomic.Bool // what /readyz is told
	log    *strings.Builder
	// handler is the API without a server around it.
	handler http.Handler
	// limit is how long the last question whether the API is ready was
	// given, and -1 when it was given no limit.
	limit atomic.Int64
}

func start(t *testing.T) *bench {
	t.Helper()
	return startAs(t)
}

// startAs is start for an API that has names of its own.
func startAs(t *testing.T, hosts ...string) *bench {
	t.Helper()
	return startWith(t, mockclaude.Marketing, hosts...)
}

// startWith is startAs with another model behind it.
func startWith(t *testing.T, model func(mockclaude.Request) mockclaude.Reply, hosts ...string) *bench {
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
		   (2, 'Can',  'C', '1990-01-01', 'tr', 'standard', '` + city + `', '905321110002', 'c@example.com'),
		   (3, 'Efe',  'E', '1990-01-01', 'tr', 'standard', '` + catalog.Cities[1] + `', null, null)`,
		`insert into channel_consents (channel, address, allowed) values
		   ('sms', '905321110001', true), ('sms', '905321110002', true), ('email', 'a@example.com', true), ('email', 'c@example.com', true)`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	ready := func(ctx context.Context) error {
		b.limit.Store(-1)
		if at, limited := ctx.Deadline(); limited {
			b.limit.Store(int64(time.Until(at)))
		}
		if b.broken.Load() {
			return errors.New("the broker: no answer")
		}
		return nil
	}
	// Slowly enough that a second request meets a text that is being written.
	claude := httptest.NewServer(mockclaude.Handler(mockclaude.Slowly(model, 20*time.Millisecond)))
	t.Cleanup(claude.Close)
	client, err := llm.New("test-key", claude.URL)
	if err != nil {
		t.Fatal(err)
	}
	by := api.Models{Reader: campaign.Asker{Model: client, Config: audience.DefaultConfig(), As: "mock"}, Author: campaign.Author{Model: client, Config: writer.DefaultConfig(), As: "mock"}, Mode: api.Mode{LLM: "mock", KeySet: true}}
	b.handler = api.New(pool, by, ready, slog.New(slog.NewTextHandler(b.log, nil)), hosts...)
	web := httptest.NewServer(b.handler)
	t.Cleanup(web.Close)
	b.url = web.URL
	return b
}

// call makes a request and returns the status and the body of the answer,
// which is always JSON.
func (b *bench) call(method, path, body string, headers ...string) (int, map[string]any) {
	b.t.Helper()
	request, err := http.NewRequest(method, b.url+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			// The name a request is sent to is not a header of Go's client.
			request.Host = headers[i+1]
			continue
		}
		request.Header.Set(headers[i], headers[i+1])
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

	click := b.reviewed(`{}`)
	approval := b.expect("the approval", "POST", "/api/campaigns/1/approve", click, http.StatusOK)
	channels, _ := approval["channels"].(map[string]any)
	sms, _ := channels["sms"].(map[string]any)
	if approval["already"] != false || sms["matched"] != float64(2) || sms["sending"] != float64(2) {
		t.Errorf("the approval: %v", approval)
	}
	b.code(b.expect("a click on another review", "POST", "/api/campaigns/1/approve", `{}`, http.StatusConflict), "approved_other")
	again := b.expect("the second click", "POST", "/api/campaigns/1/approve", click, http.StatusOK)
	// It is told how many messages there are, and no number that nobody kept.
	channels, _ = again["channels"].(map[string]any)
	sms, _ = channels["sms"].(map[string]any)
	if _, said := sms["matched"]; again["already"] != true || sms["sending"] != float64(2) || said || len(channels) != 2 {
		t.Errorf("the second approval: %v", again)
	}

	sending := b.expect("the campaign", "GET", "/api/campaigns/1", "", http.StatusOK)
	deliveries, _ := sending["deliveries"].(map[string]any)
	queued, _ := deliveries["email"].(map[string]any)
	if sending["status"] != "sending" || queued["queued"] != float64(2) {
		t.Errorf("the campaign after its approval: %v", sending)
	}
	// Approved: nothing of it changes any more.
	b.code(b.expect("a rule for an approved campaign", "PUT", "/api/campaigns/1/segment", rule, http.StatusConflict), "approved")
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
		{"a brace too many", "POST", "/api/campaigns", `{"brief": "a"}}`, http.StatusBadRequest},
		{"a value and then something else", "POST", "/api/campaigns", `{"brief": "a"}] junk`, http.StatusBadRequest},
		{"a value and then too many spaces", "POST", "/api/campaigns", `{"brief": "a"}` + strings.Repeat(" ", api.MaxBody), http.StatusBadRequest},
		{"no body", "POST", "/api/campaigns/1/approve", ``, http.StatusBadRequest},
		{"a body that is too long", "POST", "/api/campaigns", `{"brief": "` + strings.Repeat("a", api.MaxBody) + `"}`, http.StatusBadRequest},
		{"no brief", "POST", "/api/campaigns", `{"brief": " "}`, http.StatusUnprocessableEntity},
		{"a brief with a NUL", "POST", "/api/campaigns", `{"brief": "a\u0000b"}`, http.StatusUnprocessableEntity},
		{"a condition whose id holds a NUL", "PUT", "/api/campaigns/1/segment", `{"scope": "filtered", "rule": {"match": "all", "conditions": [{"id": "c\u0000", "type": "attribute", "field": "city", "operator": "in", "values": ["İstanbul"]}]}, "channels": ["sms"]}`, http.StatusUnprocessableEntity},
		{"a campaign that does not exist", "GET", "/api/campaigns/999", ``, http.StatusNotFound},
		{"an id that is none", "GET", "/api/campaigns/first", ``, http.StatusNotFound},
		{"an id below one", "PUT", "/api/campaigns/0/segment", rule, http.StatusNotFound},
		{"a rule for a campaign that does not exist", "PUT", "/api/campaigns/999/segment", rule, http.StatusNotFound},
		{"a rule the language does not have", "PUT", "/api/campaigns/1/segment", `{"scope": "filtered", "rule": {"match": "all", "conditions": [{"id": "c1", "type": "attribute", "field": "city", "operator": "in", "values": ["Atlantis"]}]}, "channels": ["sms"]}`, http.StatusUnprocessableEntity},
		{"an offer that holds a NUL", "PUT", "/api/campaigns/1/segment", `{"scope": "everyone", "channels": ["sms"], "offer": {"discount": "", "code": "A\u0000", "ends": ""}}`, http.StatusUnprocessableEntity},
		{"a rule without a channel", "PUT", "/api/campaigns/1/segment", `{"scope": "everyone", "channels": []}`, http.StatusUnprocessableEntity},
		{"a text before there is an audience", "PUT", "/api/campaigns/1/content/sms", smsText, http.StatusUnprocessableEntity},
		{"a review before there is an audience", "POST", "/api/campaigns/1/review", `{}`, http.StatusUnprocessableEntity},
		{"a way the path does not have", "DELETE", "/api/campaigns/1", ``, http.StatusMethodNotAllowed},
		{"a path that is none", "GET", "/api/customers", ``, http.StatusNotFound},
	} {
		answer := b.expect(c.what, c.method, c.path, c.body, c.status)
		// The router itself answers for a path or a method that is none.
		code := map[int]string{http.StatusBadRequest: "unreadable", http.StatusNotFound: "not_found", http.StatusUnprocessableEntity: "invalid"}[c.status]
		if answer != nil && answer["code"] != code {
			t.Errorf("%s: the code is %v, want %q: %v", c.what, answer["code"], code, answer)
		}
		if c.status == http.StatusUnprocessableEntity {
			if problems, _ := answer["problems"].([]any); len(problems) == 0 {
				t.Errorf("%s: the answer does not say what is wrong: %v", c.what, answer)
			}
		}
	}

	// Every customer, and an audience that nobody is in.
	b.expect("everyone", "PUT", "/api/campaigns/1/segment", `{"scope": "everyone", "channels": ["sms"]}`, http.StatusOK)
	b.expect("the SMS", "PUT", "/api/campaigns/1/content/sms", smsText, http.StatusOK)
	// What is wrong with a text is said in the language of who writes it, and has a code of its own.
	faulty := b.expect("a text that is too long", "PUT", "/api/campaigns/1/content/sms", `{"body": "`+strings.Repeat("uzun ", 40)+`"}`, http.StatusUnprocessableEntity)
	b.code(faulty, "faulty_text")
	if problems, _ := faulty["problems"].([]any); len(problems) == 0 || !strings.Contains(fmt.Sprint(problems...), "karakter") {
		t.Errorf("the problems of a text: %v", faulty)
	}
	b.code(b.expect("every customer, without the word for it", "POST", "/api/campaigns/1/review", `{}`, http.StatusUnprocessableEntity), "everyone")
	if _, err := b.db.Exec(context.Background(), "update channel_consents set allowed = false"); err != nil {
		t.Fatal(err)
	}
	b.code(b.expect("nobody to write to", "POST", "/api/campaigns/1/review", `{"everyone": true}`, http.StatusUnprocessableEntity), "nobody")

	var left int
	if err := b.db.QueryRow(context.Background(), "select (select count(*) from campaigns) - 1 + (select count(*) from deliveries) + (select count(*) from outbox)").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("the refused requests left %d campaigns, rows or messages behind", left)
	}
}

// A page of another site, open in a browser on the machine the API runs on,
// can send a POST without asking first. The browser says where a request
// comes from, and the API takes none that changes something from elsewhere.
func TestARequestFromAnotherSiteIsRefused(t *testing.T) {
	b := start(t)
	b.expect("a campaign", "POST", "/api/campaigns", `{"brief": "a brief"}`, http.StatusCreated)
	b.expect("the rule", "PUT", "/api/campaigns/1/segment", rule, http.StatusOK)
	b.expect("the SMS", "PUT", "/api/campaigns/1/content/sms", smsText, http.StatusOK)
	b.expect("the e-mail", "PUT", "/api/campaigns/1/content/email", mailText, http.StatusOK)

	for _, c := range []struct {
		what, method, path, body string
		headers                  []string
	}{
		{"a new campaign", "POST", "/api/campaigns", `{"brief": "from another site"}`, []string{"Sec-Fetch-Site", "cross-site", "Content-Type", "text/plain"}},
		{"an approval", "POST", "/api/campaigns/1/approve", `{"everyone": true}`, []string{"Sec-Fetch-Site", "cross-site", "Content-Type", "text/plain"}},
		{"an approval from a page on another port of this machine", "POST", "/api/campaigns/1/approve", `{}`, []string{"Sec-Fetch-Site", "same-site"}},
		{"an approval from a browser that only names the site", "POST", "/api/campaigns/1/approve", `{}`, []string{"Origin", "https://elsewhere.example"}},
		{"a rule", "PUT", "/api/campaigns/1/segment", `{"scope": "everyone", "channels": ["sms"]}`, []string{"Sec-Fetch-Site", "cross-site"}},
	} {
		status, answer := b.call(c.method, c.path, c.body, c.headers...)
		if told, _ := answer["error"].(string); status != http.StatusForbidden || told == "" || answer["code"] != "other_site" {
			t.Errorf("%s from another site: status %d with %v, want 403 and a word about it", c.what, status, answer)
		}
	}
	var left int
	err := b.db.QueryRow(context.Background(),
		`select (select count(*) from campaigns) - 1 + (select count(*) from campaigns where status <> 'draft')
		      + (select count(*) from segment_versions) - 1 + (select count(*) from deliveries)`).Scan(&left)
	if err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("the refused requests changed %d things", left)
	}

	// Reading changes nothing and is not refused; neither is the page of
	// the API's own address, nor a program that is no browser.
	if status, _ := b.call("GET", "/api/campaigns/1", "", "Sec-Fetch-Site", "cross-site"); status != http.StatusOK {
		t.Errorf("reading from another site: status %d, want 200", status)
	}
	if status, _ := b.call("POST", "/api/campaigns", `{"brief": "a second"}`, "Origin", b.url); status != http.StatusCreated {
		t.Errorf("a new campaign from the address of the API itself: status %d, want 201", status)
	}
	if status, _ := b.call("POST", "/api/campaigns/1/approve", b.reviewed(`{}`), "Sec-Fetch-Site", "same-origin"); status != http.StatusOK {
		t.Errorf("an approval from the address of the API itself: status %d, want 200", status)
	}
}

// The guard against another site compares where a request comes from with
// the name it was sent to. A page can make the two agree: it is loaded under
// a name of its own, and that name is then pointed at this machine. So the
// API answers only under the names it has.
func TestARequestSentToAnotherNameIsRefused(t *testing.T) {
	b := startAs(t, "scc.example", " Campaigns.Example:8080 ", "")
	b.expect("a campaign", "POST", "/api/campaigns", `{"brief": "a brief"}`, http.StatusCreated)

	for _, host := range []string{"evil.example:8080", "evil.example", "localhost.evil.example", "127.0.0.1.evil.example:8080", "notlocalhost"} {
		for _, c := range []struct{ what, method, path, body string }{
			{"a new campaign", "POST", "/api/campaigns", `{"brief": "under another name"}`},
			{"reading a campaign", "GET", "/api/campaigns/1", ``},
			{"a path that is none", "GET", "/", ``},
		} {
			status, answer := b.call(c.method, c.path, c.body, "Host", host, "Origin", "http://"+host)
			if told, _ := answer["error"].(string); status != http.StatusForbidden || told == "" || answer["code"] != "other_name" {
				t.Errorf("%s, sent to %s: status %d with %v, want 403 and a word about it", c.what, host, status, answer)
			}
		}
		// Whether the process is up is told under any name.
		for _, path := range []string{"/healthz", "/readyz"} {
			if status, _ := b.call("GET", path, "", "Host", host); status != http.StatusOK {
				t.Errorf("%s, sent to %s: status %d, want 200", path, host, status)
			}
		}
	}
	var campaigns int
	if err := b.db.QueryRow(context.Background(), "select count(*) from campaigns").Scan(&campaigns); err != nil {
		t.Fatal(err)
	}
	if campaigns != 1 {
		t.Errorf("there are %d campaigns, want the one that was made under the API's own name", campaigns)
	}

	// Its own names, with and without a port, in any case, and with the
	// dot a full name may end in; and the names it was given.
	for _, host := range []string{"localhost", "localhost:8080", "LOCALHOST:1", "localhost.", "127.0.0.1:8080", "[::1]:8080", "[::1]", "scc.example", "SCC.Example.:443", "campaigns.example"} {
		if status, answer := b.call("GET", "/api/campaigns/1", "", "Host", host); status != http.StatusOK {
			t.Errorf("reading a campaign, sent to %s: status %d with %v, want 200", host, status, answer)
		}
	}
}

// A caller that goes away in the middle is no fault of the server, and is
// not written down as one.
func TestARequestThatIsGivenUpIsNoFault(t *testing.T) {
	b := start(t)
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest("POST", "http://localhost/api/campaigns", strings.NewReader(`{"brief": "a brief"}`)).WithContext(gone)
	recorder := httptest.NewRecorder()
	b.handler.ServeHTTP(recorder, request)
	if recorder.Code == http.StatusCreated {
		t.Error("a request whose caller had gone made a campaign")
	}
	if said := b.log.String(); strings.Contains(said, "level=ERROR") || !strings.Contains(said, "a request was given up") {
		t.Errorf("the log: %q, want a line that the request was given up, and no error", said)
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
	b.code(answer, "failed")
	if said := b.log.String(); !strings.Contains(said, "campaigns") || !strings.Contains(said, "/api/campaigns") {
		t.Errorf("the log does not say what failed: %q", said)
	}
}

// /healthz says that the process is up, whatever else is wrong. /readyz says
// whether it should get requests.
func TestHealthAndReadiness(t *testing.T) {
	b := start(t)
	// A page has to be able to say that the mock answers although there is a key.
	if mode := b.expect("the mode", "GET", "/api/mode", "", http.StatusOK); mode["llm_mode"] != "mock" || mode["key_set"] != true {
		t.Errorf("the mode: %v", mode)
	}
	b.expect("ready", "GET", "/readyz", "", http.StatusOK)
	// What it asks has five seconds: a broker that says nothing must not
	// keep the answer, and whoever waits for it, for ever.
	if limit := time.Duration(b.limit.Load()); limit <= 0 || limit > 5*time.Second {
		t.Errorf("the question whether the API is ready was given %v, want five seconds at most", limit)
	}
	b.broken.Store(true)
	answer := b.expect("not ready", "GET", "/readyz", "", http.StatusServiceUnavailable)
	if told, _ := answer["error"].(string); !strings.Contains(told, "the broker") {
		t.Errorf("the answer does not say what is missing: %v", answer)
	}
	b.code(answer, "not_ready")
	b.expect("up, although not ready", "GET", "/healthz", "", http.StatusOK)
}

// From a brief to an approval, with the brief read by the model: here the
// mock, behind the real client. A phrase it does not know stops the campaign
// until somebody goes on without it.
func TestFromABriefThatIsRead(t *testing.T) {
	b := start(t)
	b.expect("a campaign", "POST", "/api/campaigns", `{"brief": "İstanbul'daki podcast dinleyen müşterilere %10 indirim, kod SES10."}`, http.StatusCreated)
	reading := b.expect("the brief is read", "POST", "/api/campaigns/1/audience", `{}`, http.StatusOK)
	// The page sees by it whether what came out is about the brief that it shows.
	if now := b.expect("the campaign", "GET", "/api/campaigns/1", "", http.StatusOK); reading["brief"] == nil || reading["brief"] != now["brief"] {
		t.Errorf("the reading is of the brief %v, and the campaign has %v", reading["brief"], now["brief"])
	}
	if reading["outcome"] != "needs_decision" || reading["version"] != float64(1) || reading["current"] != true || reading["stored"] != false {
		t.Fatalf("the reading: %v", reading)
	}
	again := b.expect("the same brief again", "POST", "/api/campaigns/1/audience", `{}`, http.StatusOK)
	if again["stored"] != true || again["version"] != float64(2) {
		t.Errorf("the same brief again: %v, want the stored answer", again)
	}
	if fresh := b.expect("asked anew", "POST", "/api/campaigns/1/audience", `{"fresh": true}`, http.StatusOK); fresh["stored"] != false {
		t.Errorf("asked anew: %v", fresh)
	}
	b.expect("the SMS", "PUT", "/api/campaigns/1/content/sms", smsText, http.StatusOK)
	b.expect("the e-mail", "PUT", "/api/campaigns/1/content/email", mailText, http.StatusOK)
	refused := b.expect("a review with an open phrase", "POST", "/api/campaigns/1/review", `{}`, http.StatusUnprocessableEntity)
	if problems, _ := refused["problems"].([]any); len(problems) != 1 || !strings.Contains(problems[0].(string), "podcast") {
		t.Errorf("the refusal: %v", refused)
	}
	b.code(b.expect("a decision about an old version", "POST", "/api/campaigns/1/phrases/1/drop", `{"version": 1}`, http.StatusConflict), "moved")
	b.code(b.expect("a decision about a phrase that is mapped", "POST", "/api/campaigns/1/phrases/0/drop", `{"version": 3}`, http.StatusUnprocessableEntity), "invalid")
	b.expect("a decision about no phrase", "POST", "/api/campaigns/1/phrases/one/drop", `{"version": 3}`, http.StatusNotFound)
	without := b.expect("without the phrase", "POST", "/api/campaigns/1/phrases/1/drop", `{"version": 3}`, http.StatusOK)
	if without["version"] != float64(4) || !strings.Contains(without["rule"].(string), "İstanbul") {
		t.Errorf("without the phrase: %v", without)
	}
	status := b.expect("the campaign", "GET", "/api/campaigns/1", "", http.StatusOK)
	seen, _ := status["audience"].(map[string]any)
	offer, _ := seen["offer"].(map[string]any)
	if status["version"] != float64(4) || offer["code"] != "SES10" {
		t.Errorf("the campaign: %v", status)
	}
	b.expect("the approval", "POST", "/api/campaigns/1/approve", b.reviewed(`{}`), http.StatusOK)
	if said := b.log.String(); said != "" {
		t.Errorf("requests without a fault were logged: %q", said)
	}
}

// Another brief, another offer, and a model that does not answer.
func TestABriefIsWrittenAnew(t *testing.T) {
	b := start(t)
	b.expect("a campaign", "POST", "/api/campaigns", `{"brief": "mock:mesgul"}`, http.StatusCreated)
	answer := b.expect("a model with no room", "POST", "/api/campaigns/1/audience", `{}`, http.StatusBadGateway)
	b.code(answer, "no_answer")
	if told, _ := answer["error"].(string); !strings.Contains(told, "Claude") || strings.Contains(told, "529") {
		t.Errorf("the caller is told %v", answer)
	}
	if said := b.log.String(); !strings.Contains(said, "529") {
		t.Errorf("the log does not say what the model answered: %q", said)
	}
	// Another try helps against that, and not against a key that is refused.
	b.expect("a brief for a key that is refused", "PUT", "/api/campaigns/1/brief", `{"brief": "mock:anahtar"}`, http.StatusOK)
	answer = b.expect("a key that is refused", "POST", "/api/campaigns/1/audience", `{}`, http.StatusBadGateway)
	b.code(answer, "key_refused")
	if told, _ := answer["error"].(string); strings.Contains(told, "in a moment") || strings.Contains(told, "401") {
		t.Errorf("the caller is told %v", answer)
	}
	b.expect("another brief", "PUT", "/api/campaigns/1/brief", `{"brief": "İstanbul'daki müşterilere yazalım."}`, http.StatusOK)
	b.expect("no brief", "PUT", "/api/campaigns/1/brief", `{"brief": ""}`, http.StatusUnprocessableEntity)
	b.expect("a brief for nobody", "PUT", "/api/campaigns/999/brief", `{"brief": "x"}`, http.StatusNotFound)
	if reading := b.expect("it is read", "POST", "/api/campaigns/1/audience", `{}`, http.StatusOK); reading["outcome"] != "ready" {
		t.Errorf("the reading: %v", reading)
	}
	b.expect("another offer", "PUT", "/api/campaigns/1/segment", strings.TrimSuffix(rule, "}")+`, "offer": {"discount": "%30", "code": "", "ends": ""}}`, http.StatusOK)
	status := b.expect("the campaign", "GET", "/api/campaigns/1", "", http.StatusOK)
	seen, _ := status["audience"].(map[string]any)
	if offer, _ := seen["offer"].(map[string]any); offer["discount"] != "%30" {
		t.Errorf("the offer: %v", seen["offer"])
	}
	refused := b.expect("a brief the mock declines", "PUT", "/api/campaigns/1/brief", `{"brief": "mock:ret"}`, http.StatusOK)
	if reading := b.expect("it is declined", "POST", "/api/campaigns/1/audience", `{}`, http.StatusOK); reading["outcome"] != "refused" || reading["version"] != nil {
		t.Errorf("a refusal: %v after %v", reading, refused)
	}
	b.expect("nobody to read for", "POST", "/api/campaigns/999/audience", `{}`, http.StatusNotFound)
}

// The numbers for whoever watches the system, and for the page of a
// campaign. The first are asked under any name, like health.
func TestTheNumbers(t *testing.T) {
	b := start(t)
	b.ready("İstanbul'daki müşterilere %10 indirim, kod SES10.")
	progress := b.expect("the progress", "GET", "/api/campaigns/1/progress", "", http.StatusOK)
	if channels, _ := progress["channels"].(map[string]any); progress["status"] != "draft" || len(channels) != 2 {
		t.Errorf("the progress: %v", progress)
	}
	b.expect("the progress of nothing", "GET", "/api/campaigns/999/progress", "", http.StatusNotFound)
	b.expect("the progress of a word", "GET", "/api/campaigns/x/progress", "", http.StatusNotFound)

	request := httptest.NewRequest("GET", "http://api:8080/metrics", http.NoBody)
	page := httptest.NewRecorder()
	b.handler.ServeHTTP(page, request)
	if page.Code != http.StatusOK || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/plain; version=0.0.4") ||
		!strings.Contains(page.Body.String(), `scc_llm_calls{model="mock",step="audience",stop_reason="end_turn"} 1`) || !strings.Contains(page.Body.String(), "scc_outbox_unpublished 0") {
		t.Errorf("status %d, %v:\n%s", page.Code, page.Header(), page.Body.String())
	}
}
