package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// The bare flow, end to end, with every process that compose runs: the API
// takes a brief, a rule and two texts and approves the campaign, the workers
// carry its messages to the provider, and the API says when every row is
// sent.
func TestFromTheAPIToTheProvider(t *testing.T) {
	s := newStage(t)
	api, served, stop := s.serve()
	s.work()

	for _, step := range []struct{ method, path, body string }{
		{"POST", "/api/campaigns", `{"brief": "Bütün müşterilerimize %20 indirim, kod BAHAR20."}`},
		{"POST", "/api/campaigns/1/audience", `{}`},
		{"PUT", "/api/campaigns/1/content/email", `{"subject": "Size özel", "body": "Merhaba {{first_name}}"}`},
	} {
		if status, answer := ask(t, step.method, api+step.path, step.body); status != http.StatusOK && status != http.StatusCreated {
			t.Fatalf("%s %s: status %d, %v", step.method, step.path, status, answer)
		}
	}
	// The SMS is written by the model, the e-mail above by a person.
	stream, err := http.Post(api+"/api/campaigns/1/content/sms/generate", "application/json", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	written, err := io.ReadAll(stream.Body)
	_ = stream.Body.Close()
	if err != nil || !strings.Contains(string(written), "event: final") || !strings.Contains(string(written), "BAHAR20") {
		t.Fatalf("the SMS: %s, %v", written, err)
	}
	status, review := ask(t, "POST", api+"/api/campaigns/1/review", `{"everyone": true}`)
	if status != http.StatusCreated {
		t.Fatalf("the review: status %d, %v", status, review)
	}
	if status, answer := ask(t, "POST", api+"/api/campaigns/1/approve", fmt.Sprintf(`{"review": %v, "accepted": true}`, review["id"])); status != http.StatusOK {
		t.Fatalf("the approval: status %d, %v", status, answer)
	}
	var campaign map[string]any
	sent := func(channel string) float64 {
		deliveries, _ := campaign["deliveries"].(map[string]any)
		states, _ := deliveries[channel].(map[string]any)
		n, _ := states["sent"].(float64)
		return n
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if _, campaign = ask(t, "GET", api+"/api/campaigns/1", ""); sent("sms") == 1 && sent("email") == 1 {
			break
		}
	}
	if sent("sms") != 1 || sent("email") != 1 {
		t.Fatalf("the campaign, as the API tells it: %v", campaign)
	}
	var accepted int
	if err := s.record.QueryRow(context.Background(), "select count(*) from requests where result = 'accepted'").Scan(&accepted); err != nil {
		t.Fatal(err)
	}
	if accepted != 2 {
		t.Errorf("the provider accepted %d messages, want the SMS and the e-mail", accepted)
	}

	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the API ended with %v, want no error after a stop", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the API did not stop")
	}
}

// Ready means that the database has the schema of this build and the broker
// has the queues as they are designed. Asking puts back a binding that is
// missing, and finds a queue whose arguments are not the designed ones. The
// command of the healthcheck says the same.
func TestTheAPISaysWhetherItIsReady(t *testing.T) {
	s := newStage(t)
	api, _, _ := s.serve()
	health := func() error {
		var discard bytes.Buffer
		return run(context.Background(), []string{"api-health"}, env(map[string]string{"API_URL": api}), &discard)
	}
	if status, answer := ask(t, "GET", api+"/readyz", ""); status != http.StatusOK {
		t.Fatalf("a fresh API: status %d, %v", status, answer)
	}
	if err := health(); err != nil {
		t.Errorf("api-health for an API that is ready: %v", err)
	}

	ch, err := testbroker.Dial(t, s.vhost).Channel()
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.Confirm(false); err != nil {
		t.Fatal(err)
	}
	returns := ch.NotifyReturn(make(chan amqp.Return, 1))
	routed := func() bool {
		confirmation, err := ch.PublishWithDeferredConfirmWithContext(context.Background(), "notifications", "retry.sms", true, false, amqp.Publishing{Body: []byte("{}")})
		if err != nil {
			t.Fatal(err)
		}
		confirmation.Wait()
		select {
		case <-returns:
			return false
		default:
			return true
		}
	}
	if err := ch.QueueUnbind("retry.sms", "retry.sms", "notifications", nil); err != nil {
		t.Fatal(err)
	}
	if routed() {
		t.Fatal("the test did not take the binding away")
	}
	if status, answer := ask(t, "GET", api+"/readyz", ""); status != http.StatusOK {
		t.Errorf("an API whose broker lacks a binding: status %d, %v; want ready, and the binding put back", status, answer)
	}
	if !routed() {
		t.Error("asking whether the API is ready did not put the binding back")
	}

	// A queue with other arguments than the designed ones.
	if _, err := ch.QueueDelete("dlq.email", false, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := ch.QueueDeclare("dlq.email", true, false, false, false, amqp.Table{"x-queue-type": "quorum", "x-delivery-limit": int32(5)}); err != nil {
		t.Fatal(err)
	}
	status, answer := ask(t, "GET", api+"/readyz", "")
	if told, _ := answer["error"].(string); status != http.StatusServiceUnavailable || !strings.Contains(told, "dlq.email") {
		t.Errorf("an API whose broker has a queue with other arguments: status %d, %v; want 503 and the name of the queue", status, answer)
	}
	if err := health(); err == nil || !strings.Contains(err.Error(), "not ready") {
		t.Errorf("api-health for an API that is not ready: %v", err)
	}
	if status, _ := ask(t, "GET", api+"/healthz", ""); status != http.StatusOK {
		t.Errorf("/healthz of an API that is up and not ready: status %d", status)
	}
	var discard bytes.Buffer
	if err := run(context.Background(), []string{"api-health"}, env(map[string]string{"API_URL": "http://127.0.0.1:1"}), &discard); err == nil {
		t.Error("api-health for an API that is not there ended without an error")
	}
}

// What an API needs and does not have: it says so and ends.
func TestAnAPIThatCannotStart(t *testing.T) {
	s := newStage(t)
	with := func(name, value string) func(string) string {
		changed := map[string]string{"API_ADDR": "127.0.0.1:0"}
		for k, v := range s.env {
			changed[k] = v
		}
		changed[name] = value
		return env(changed)
	}
	for what, c := range map[string]struct {
		env  func(string) string
		says string
	}{
		"no database":                    {with("DATABASE_URL", ""), "DATABASE_URL is not set"},
		"no broker":                      {with("AMQP_URL", ""), "AMQP_URL is not set"},
		"nobody to read a brief":         {with("LLM_MOCK_URL", ""), "LLM_MOCK_URL is not set"},
		"a real mode without a key":      {with("LLM_MODE", "real"), "ANTHROPIC_API_KEY is not set"},
		"a database without the schema":  {with("DATABASE_URL", testdb.New(t)), "the database: "},
		"a broker that is not there":     {with("AMQP_URL", "amqp://guest:guest@127.0.0.1:1/"), "the broker: connect"},
		"an address it cannot listen on": {with("API_ADDR", "256.0.0.1:0"), "listen on"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		var out bytes.Buffer
		err := run(ctx, []string{"api"}, c.env, &out)
		cancel()
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: the API ended with %v, want an error that says %q", what, err, c.says)
		}
	}
}

// A broker that takes the connection and then says nothing. The question
// whether the queues are there gives up when its time is over, and does not
// wait for the handshake, which the client gives thirty seconds.
func TestTheQueuesAreNotAskedForLongerThanTheCallerWaits(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var taken []net.Conn
	t.Cleanup(func() {
		_ = listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range taken {
			_ = conn.Close()
		}
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			taken = append(taken, conn)
			mu.Unlock()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	asked := make(chan error, 1)
	go func() { asked <- declareQueues(ctx, "amqp://guest:guest@"+listener.Addr().String()+"/") }()
	select {
	case err := <-asked:
		if err == nil || !strings.Contains(err.Error(), "no answer in time") {
			t.Errorf("the queues of a broker that says nothing: %v, want the word that no answer came in time", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the question was still open five seconds after its time was over")
	}
}

// The names the API has next to localhost come from API_HOSTS.
func TestTheAPIAnswersUnderTheNamesItIsGiven(t *testing.T) {
	s := newStage(t)
	s.env["API_HOSTS"] = "scc.example, campaigns.example"
	api, _, _ := s.serve()
	for host, want := range map[string]int{"scc.example": http.StatusNotFound, "campaigns.example:8080": http.StatusNotFound, "other.example": http.StatusForbidden} {
		request, err := http.NewRequest("GET", api+"/api/campaigns/999", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = host
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != want {
			t.Errorf("a campaign that does not exist, asked for under the name %s: status %d, want %d", host, response.StatusCode, want)
		}
	}
}

// A text that was being written when the API was killed will not come. The
// next API says so when it starts, and not two minutes later.
func TestTheAPIGivesUpTextsOfAProcessBeforeIt(t *testing.T) {
	s := newStage(t)
	ctx := context.Background()
	db := testdb.Connect(t, s.env["DATABASE_URL"])
	var id int64
	if err := db.QueryRow(ctx, "insert into campaigns (brief) values ('x') returning id").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `with v as (insert into segment_versions (campaign_id, brief_hash, rule, channels, criteria, offer, origin, schema_version, catalog_version)
		values ($1, 'x', null, '{sms}', '[]', '{}', 'human', '1', '1') returning id)
		insert into content_versions (campaign_id, segment_version_id, channel, status, origin) select $1, id, 'sms', 'generating', 'model' from v`, id); err != nil {
		t.Fatal(err)
	}
	s.serve()
	var state string
	if err := db.QueryRow(ctx, "select status from content_versions").Scan(&state); err != nil || state != "failed" {
		t.Errorf("the text of the process before is %q, %v", state, err)
	}
}

// The image names the folder of the page, and the API serves it next to its
// own answers. A folder without a page is a build that went wrong.
func TestTheAPIServesThePage(t *testing.T) {
	s := newStage(t)
	folder := t.TempDir()
	s.env["WEB_DIR"] = folder
	settings := map[string]string{"API_ADDR": "127.0.0.1:0"}
	for name, value := range s.env {
		settings[name] = value
	}
	if err := run(context.Background(), []string{"api"}, env(settings), io.Discard); err == nil || !strings.Contains(err.Error(), "WEB_DIR holds no page") {
		t.Fatalf("a folder without a page: %v", err)
	}
	if err := os.WriteFile(filepath.Join(folder, "index.html"), []byte("<title>the page</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	api, served, stop := s.serve()
	if status, body := fetch(t, api+"/kampanya/1"); status != http.StatusOK || !strings.Contains(body, "the page") {
		t.Errorf("the page: %d, %q", status, body)
	}
	if status, answer := ask(t, "GET", api+"/api/campaigns/1", ""); status != http.StatusNotFound || answer["code"] != "not_found" {
		t.Errorf("the API next to it: %d, %v", status, answer)
	}
	stop()
	if err := <-served; err != nil {
		t.Error(err)
	}
}
