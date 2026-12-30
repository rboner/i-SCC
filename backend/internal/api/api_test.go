package api_test

import (
	"bufio"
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
	claude := httptest.NewServer(mockclaude.Handler(mockclaude.Marketing))
	t.Cleanup(claude.Close)
	model, err := llm.New("test-key", claude.URL)
	if err != nil {
		t.Fatal(err)
	}
	by := api.Models{Reader: campaign.Asker{Model: model, Config: audience.DefaultConfig(), As: "mock"}, Author: campaign.Author{Model: model, Config: writer.DefaultConfig(), As: "mock"}, Mode: api.Mode{LLM: "mock", KeySet: true}}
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

// code checks the word by which a page knows what went wrong.
func (b *bench) code(answer map[string]any, want string) {
	b.t.Helper()
	if answer["code"] != want {
		b.t.Errorf("code %v, want %q: %v", answer["code"], want, answer)
	}
}

func (b *bench) expect(what, method, path, body string, status int) map[string]any {
	b.t.Helper()
	got, answer := b.call(method, path, body)
	if got != status {
		b.t.Errorf("%s: %s %s answered %d with %v, want %d", what, method, path, got, answer, status)
	}
	return answer
}

// reviewed opens a review of campaign 1 and returns the approval of it, with
// everything it lists accepted: what a page does between two clicks.
func (b *bench) reviewed(body string) string {
	b.t.Helper()
	r := b.expect("the review", "POST", "/api/campaigns/1/review", body, http.StatusCreated)
	return fmt.Sprintf(`{"review": %v, "accepted": true}`, r["id"])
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

// deaf is a page whose connection takes nothing: a write to it fails once
// its time is over. One without a time would never end; it fails here all the
// same, and is counted.
type deaf struct {
	header          http.Header
	writes, endless int
	until           time.Time
}

func (d *deaf) Header() http.Header                { return d.header }
func (d *deaf) WriteHeader(int)                    {}
func (d *deaf) FlushError() error                  { return errors.New("i/o timeout") }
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

// The way to an approval and what stops it, as a page meets it: a list to
// accept, a review that is not the newest, and a difference with names.
func TestAReviewAndItsApproval(t *testing.T) {
	b := start(t)
	b.ready("İstanbul'daki müşterilere %10 indirim, kod SES10.")
	for _, channel := range []string{"sms", "email"} {
		b.expect("the text", "PUT", "/api/campaigns/1/content/"+channel, map[string]string{"sms": smsText, "email": mailText}[channel], http.StatusOK)
	}
	var customers float64
	if err := b.db.QueryRow(context.Background(), "select count(*) from customers").Scan(&customers); err != nil {
		t.Fatal(err)
	}
	reach := b.expect("the reach", "GET", "/api/campaigns/1/reach", "", http.StatusOK)
	if conditions, _ := reach["conditions"].(map[string]any); reach["matched"] != float64(2) || reach["customers"] != customers || len(conditions) != 1 {
		t.Errorf("the reach: %v", reach)
	}
	r := b.expect("the review", "POST", "/api/campaigns/1/review", `{}`, http.StatusCreated)
	list, _ := r["to_accept"].([]any)
	channels, _ := r["channels"].(map[string]any)
	sms, _ := channels["sms"].(map[string]any)
	counts, _ := sms["counts"].(map[string]any)
	longest, _ := sms["longest"].(map[string]any)
	if len(list) != 4 || counts["sending"] != float64(2) || sms["most_parts"] != float64(1) || !strings.Contains(fmt.Sprint(longest["body"]), "Merhaba") || r["expires_at"] == nil {
		t.Errorf("the review: %v", r)
	}
	approve := func(accepted bool) string { return fmt.Sprintf(`{"review": %v, "accepted": %v}`, r["id"], accepted) }
	b.code(b.expect("without accepting", "POST", "/api/campaigns/1/approve", approve(false), http.StatusUnprocessableEntity), "not_accepted")
	b.code(b.expect("another review", "POST", "/api/campaigns/1/approve", `{"review": 999, "accepted": true}`, http.StatusConflict), "review_over")
	if _, err := b.db.Exec(context.Background(), "update channel_consents set allowed = false where channel = 'sms' and address = (select phone from customers where id = 1)"); err != nil {
		t.Fatal(err)
	}
	refused := b.expect("somebody has left", "POST", "/api/campaigns/1/approve", approve(true), http.StatusConflict)
	b.code(refused, "changed")
	changed, _ := refused["changed"].(map[string]any)
	left, _ := changed["left"].([]any)
	if len(left) != 1 || changed["left_count"] != float64(1) || changed["joined_count"] != float64(0) || !strings.Contains(fmt.Sprint(left[0]), "name:") {
		t.Errorf("the difference: %v", refused)
	}
	// Each kind of difference has its own words in the answer.
	differs := func(what string, change func(), want string) {
		t.Helper()
		body := b.reviewed(`{}`)
		change()
		refused := b.expect(what, "POST", "/api/campaigns/1/approve", body, http.StatusConflict)
		changed, _ := refused["changed"].(map[string]any)
		joined, _ := changed["joined"].([]any)
		if got := fmt.Sprintf("%v left, %v joined, %d by name, %v texts, edited %v", changed["left_count"], changed["joined_count"], len(joined), changed["texts"], changed["edited"]); got != want || changed["everyone"] != false {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	do := func(sql string) func() {
		return func() {
			t.Helper()
			if _, err := b.db.Exec(context.Background(), sql); err != nil {
				t.Fatal(err)
			}
		}
	}
	differs("somebody has come", do("update channel_consents set allowed = true"), "0 left, 1 joined, 1 by name, 0 texts, edited false")
	differs("a name", do("update customers set first_name = 'Derya' where id = 1"), "0 left, 0 joined, 0 by name, 1 texts, edited false")
	differs("the offer", func() {
		b.expect("another offer", "PUT", "/api/campaigns/1/segment", strings.TrimSuffix(rule, "}")+`, "offer": {"discount": "%5", "code": "", "ends": ""}}`, http.StatusOK)
	}, "0 left, 0 joined, 0 by name, 0 texts, edited true")
	b.code(b.expect("a review of the audience before that", "POST", "/api/campaigns/1/review", `{"version": 1}`, http.StatusConflict), "moved")
	// Everybody moves to İstanbul, and back.
	body := b.reviewed(`{}`)
	do("create table lived as select id, city from customers; update customers set city = 'İstanbul'")()
	refused = b.expect("everybody has come", "POST", "/api/campaigns/1/approve", body, http.StatusConflict)
	if changed, _ := refused["changed"].(map[string]any); changed["everyone"] != true || changed["everyone_now"] != true {
		t.Errorf("everybody has come: %v", refused)
	}
	do("update customers c set city = l.city from lived l where l.id = c.id")()
	b.expect("the approval", "POST", "/api/campaigns/1/approve", b.reviewed(`{}`), http.StatusOK)
	settings := b.expect("the catalogue", "GET", "/api/catalog", "", http.StatusOK)
	values, _ := settings["values"].(map[string]any)
	measured, _ := settings["text"].(map[string]any)
	if cities, _ := values["city"].([]any); len(values) != 4 || len(cities) == 0 || measured["sms"] != float64(160) || measured["subject"] != float64(80) || measured["first_name"] != "{{first_name}}" ||
		fmt.Sprint(settings["most"]) != "map[age:120 min_count:1000 within_days:365]" {
		t.Errorf("the catalogue: %v", settings)
	}
	all := b.expect("the list", "GET", "/api/campaigns", "", http.StatusOK)
	if entries, _ := all["campaigns"].([]any); len(entries) != 1 || !strings.Contains(fmt.Sprint(entries[0]), "status:sending") {
		t.Errorf("the list: %v", all)
	}
}
