package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/api"
	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/mockclaude"
	"github.com/rboner/i-SCC/backend/internal/provider"
	"github.com/rboner/i-SCC/backend/internal/seed"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestACallItCannotMakeSenseOfIsAUsageError(t *testing.T) {
	for _, args := range [][]string{
		nil, {"serve"}, {"migrate", "now"}, {"provider", "now"}, {"worker", "now"}, {"api", "now"}, {"api-health", "now"}, {"llm-mock", "now"},
		{"outage"}, {"outage", "sms"}, {"outage", "sms", "soon"}, {"outage", "sms", "-1"},
		{"outage", "push", "10"}, {"throttle", "sms", "10", "20"},
	} {
		var out bytes.Buffer
		if err := run(context.Background(), args, env(nil), &out); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want the usage error", args, err)
		}
	}
}

func TestWithoutADatabaseAddressItSaysSo(t *testing.T) {
	for _, command := range []string{"migrate", "seed"} {
		var out bytes.Buffer
		err := run(context.Background(), []string{command}, env(nil), &out)
		if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
			t.Errorf("run(%q) without DATABASE_URL = %v, want an error that names DATABASE_URL", command, err)
		}
	}
}

// The path `docker compose up` takes: migrate, then seed, on an empty
// database. And once more, as on every later start.
func TestMigrateThenSeedFillsAnEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	url := testdb.New(t)
	database := env(map[string]string{"DATABASE_URL": url})

	said := func(command string) string {
		t.Helper()
		var out bytes.Buffer
		if err := run(ctx, []string{command}, database, &out); err != nil {
			t.Fatalf("scc %s: %v", command, err)
		}
		return out.String()
	}
	said("migrate")
	if got := said("seed"); !strings.Contains(got, "added") {
		t.Errorf("the first seed said %q, want it to say that it added customers", got)
	}

	conn := testdb.Connect(t, url)
	var customers int
	if err := conn.QueryRow(ctx, "select count(*) from customers").Scan(&customers); err != nil {
		t.Fatal(err)
	}
	if customers != seed.Customers {
		t.Fatalf("%d customers after migrate and seed, want %d", customers, seed.Customers)
	}

	said("migrate")
	if got := said("seed"); !strings.Contains(got, "nothing was added") {
		t.Errorf("the second seed said %q, want it to say that nothing was added", got)
	}
}

// main itself, in a process of its own: a failure has to end with exit code 1.
// With 0, compose would take a failed migrate for a finished one and start
// the seed after it. The test is the Go reviewer's.
func TestAFailureExitsWithOne(t *testing.T) {
	if os.Getenv("SCC_TEST_MAIN") == "1" {
		os.Args = []string{"scc", "migrate"}
		main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestAFailureExitsWithOne$")
	cmd.Env = append(os.Environ(), "SCC_TEST_MAIN=1", "DATABASE_URL=")
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("scc migrate without DATABASE_URL ended with %v, want exit code 1", err)
	}
}

// A call that makes no sense ends with 2 and says how the binary is used, and
// before that what was wrong, when there is more to say than that.
func TestAWrongCallSaysWhatIsWrong(t *testing.T) {
	if args := os.Getenv("SCC_TEST_ARGS"); args != "" {
		os.Args = append([]string{"scc"}, strings.Fields(args)...)
		main()
		return
	}
	for args, says := range map[string]string{"republish-overdue 1 5m": `scc: usage: "5m" is no number of seconds from 1 to 1000000` + "\nusage: scc <command>\n", "nonsense": "usage: scc <command>\n"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAWrongCallSaysWhatIsWrong$") //nolint:gosec // this test
		cmd.Env = append(os.Environ(), "SCC_TEST_ARGS="+args)
		var said bytes.Buffer
		cmd.Stderr = &said
		err := cmd.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.HasPrefix(said.String(), says) {
			t.Errorf("scc %s ended with %v and said %q", args, err, said.String())
		}
	}
}

// lines is where a command writes, read by the test while the command runs.
type lines struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// The provider as compose runs it, and the commands that `make outage` and
// the healthcheck of its container use.
func TestTheProviderServesAndTakesItsCommands(t *testing.T) {
	stopGrace = 200 * time.Millisecond
	t.Cleanup(func() { stopGrace = 5 * time.Second })
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var out lines
	served := make(chan error, 1)
	go func() {
		served <- run(ctx, []string{"provider"}, env(map[string]string{
			"PROVIDER_DATABASE_URL": testdb.New(t),
			"PROVIDER_ADDR":         "127.0.0.1:0",
			"PROVIDER_FAULTS":       "off",
		}), &out)
	}()
	// The port is chosen by the system; the first line says which.
	var address string
	for deadline := time.Now().Add(10 * time.Second); address == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if line, _, found := strings.Cut(out.String(), "\n"); found {
			address = strings.TrimPrefix(line, "provider: listening on ")
		}
		select {
		case err := <-served:
			t.Fatalf("the provider stopped before it served: %v", err)
		default:
		}
	}
	if address == "" {
		t.Fatal("the provider did not say where it listens")
	}
	at := env(map[string]string{"PROVIDER_URL": "http://" + address})
	command := func(args ...string) error {
		var discard bytes.Buffer
		return run(context.Background(), args, at, &discard)
	}
	send := func(key string) int {
		t.Helper()
		request, err := http.NewRequest(http.MethodPost, "http://"+address+"/v1/messages",
			strings.NewReader(`{"channel": "sms", "address": "905321110001", "text": "hello"}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Idempotency-Key", key)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		return response.StatusCode
	}

	if err := command("provider-health"); err != nil {
		t.Fatalf("provider-health: %v", err)
	}
	if status := send("k1"); status != http.StatusOK {
		t.Errorf("a message: status %d", status)
	}
	if err := command("outage", "sms", "60"); err != nil {
		t.Fatalf("outage: %v", err)
	}
	if status := send("k2"); status != http.StatusServiceUnavailable {
		t.Errorf("a message in the outage: status %d, want 503", status)
	}
	if err := command("outage", "all", "0"); err != nil {
		t.Fatalf("end the outage: %v", err)
	}
	// What the provider refuses is no success of the command, and switches nothing on.
	if err := command("outage", "sms", "86401"); err == nil || !strings.Contains(err.Error(), "400") {
		t.Errorf("an outage of more than a day: %v, want the word that the provider refused it", err)
	}
	if status := send("k2b"); status != http.StatusOK {
		t.Errorf("a message after an outage that was refused: status %d, want 200", status)
	}
	if err := command("throttle", "all", "60"); err != nil {
		t.Fatalf("throttle: %v", err)
	}
	if status := send("k3"); status != http.StatusTooManyRequests {
		t.Errorf("a message in the throttle: status %d, want 429", status)
	}

	// A connection on which no request ever comes. A server waits for such a
	// one when it is asked to stop; the provider must stop all the same, and
	// without calling that a failure.
	silent, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	// The server has to have seen the connection before it is told to stop.
	if err := command("provider-health"); err != nil {
		t.Fatalf("provider-health: %v", err)
	}

	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the provider stopped with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the provider did not stop when its context ended")
	}
	// Nobody answers now, and the health command says so.
	if err := command("provider-health"); err == nil {
		t.Error("provider-health is content with a provider that has stopped")
	}
}

// The command brings its database, also when the server has none under that
// name, and an outage that was switched on outlives a restart of the
// process.
func TestTheProviderIsStartedTwice(t *testing.T) {
	stopGrace = 200 * time.Millisecond
	t.Cleanup(func() { stopGrace = 5 * time.Second })
	ctx := context.Background()
	there := testdb.New(t)
	address, err := url.Parse(there)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(address.Path, "/") + "_provider"
	address.Path = "/" + name
	admin := testdb.Connect(t, there)
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "drop database if exists "+name+" with (force)"); err != nil {
			t.Error(err)
		}
	})
	start := func() (at string, stop func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(ctx)
		out, served := &lines{}, make(chan error, 1)
		go func() {
			served <- run(ctx, []string{"provider"}, env(map[string]string{"PROVIDER_DATABASE_URL": address.String(), "PROVIDER_ADDR": "127.0.0.1:0", "PROVIDER_FAULTS": "off"}), out)
		}()
		for deadline := time.Now().Add(10 * time.Second); at == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if line, _, found := strings.Cut(out.String(), "\n"); found {
				at = "http://" + strings.TrimPrefix(line, "provider: listening on ")
			}
			select {
			case err := <-served:
				t.Fatalf("the provider stopped before it served: %v", err)
			default:
			}
		}
		return at, func() {
			cancel()
			if err := <-served; err != nil {
				t.Errorf("the provider stopped with %v", err)
			}
		}
	}
	at, stop := start()
	if err := run(ctx, []string{"outage", "sms", "60"}, env(map[string]string{"PROVIDER_URL": at}), io.Discard); err != nil {
		t.Fatal(err)
	}
	stop()
	at, stop = start()
	defer stop()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, at+"/v1/messages", strings.NewReader(`{"channel": "sms", "address": "905321110001", "text": "hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Idempotency-Key", "k")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("a message in the outage, after a restart: status %d, want 503", response.StatusCode)
	}
}

func TestTheProviderRefusesSettingsItCannotRead(t *testing.T) {
	for name, value := range map[string]string{
		"PROVIDER_FAULTS":         "some",
		"PROVIDER_RETRYABLE_RATE": "2",
		"PROVIDER_LOST_RATE":      "often",
		"PROVIDER_THROTTLE_RATE":  "NaN",
		"PROVIDER_SLOW_RATE":      "-0.1",
		"PROVIDER_RETRY_AFTER":    "minutes",
	} {
		var out bytes.Buffer
		err := run(context.Background(), []string{"provider"}, env(map[string]string{
			"PROVIDER_DATABASE_URL": "postgres://nobody@127.0.0.1:1/none",
			name:                    value,
		}), &out)
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: %v, want an error that names the setting", name, value, err)
		}
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"provider"}, env(nil), &out); err == nil || !strings.Contains(err.Error(), "PROVIDER_DATABASE_URL") {
		t.Errorf("without PROVIDER_DATABASE_URL: %v", err)
	}
}

func TestTheProviderReadsItsSettings(t *testing.T) {
	defaults := provider.DefaultConfig()
	if cfg, err := providerConfig(env(nil)); err != nil || cfg != defaults {
		t.Errorf("with nothing set: %+v, %v; want the defaults", cfg, err)
	}
	if cfg, err := providerConfig(env(map[string]string{"PROVIDER_FAULTS": "on"})); err != nil || cfg != defaults {
		t.Errorf("with the faults on: %+v, %v; want the defaults", cfg, err)
	}

	// Off: no fault and no delay, and the limit stays.
	off, err := providerConfig(env(map[string]string{"PROVIDER_FAULTS": "off"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (provider.Config{Limit: defaults.Limit, RetryAfter: defaults.RetryAfter, SlowDelay: defaults.SlowDelay}); off != want {
		t.Errorf("with the faults off: %+v, want %+v", off, want)
	}

	// Each setting reaches its own field, also with the faults off.
	set, err := providerConfig(env(map[string]string{
		"PROVIDER_FAULTS":         "off",
		"PROVIDER_RETRYABLE_RATE": "0.5",
		"PROVIDER_PERMANENT_RATE": "0.25",
		"PROVIDER_THROTTLE_RATE":  "0.125",
		"PROVIDER_LOST_RATE":      "1",
		"PROVIDER_SLOW_RATE":      "0",
		"PROVIDER_RETRY_AFTER":    "date",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := provider.Config{
		Limit: defaults.Limit, RetryableRate: 0.5, PermanentRate: 0.25, ThrottleRate: 0.125, LostRate: 1,
		RetryAfter: provider.RetryAfterDate, SlowDelay: defaults.SlowDelay,
	}
	if set != want {
		t.Errorf("with every setting: %+v, want %+v", set, want)
	}
	for _, form := range []string{provider.RetryAfterSeconds, provider.RetryAfterDate, provider.RetryAfterMixed} {
		if cfg, err := providerConfig(env(map[string]string{"PROVIDER_RETRY_AFTER": form})); err != nil || cfg.RetryAfter != form {
			t.Errorf("PROVIDER_RETRY_AFTER=%s: %q, %v", form, cfg.RetryAfter, err)
		}
	}
}

// With the faults off, one of them can be switched on again by its own
// setting, and a slow answer is then as slow as it is by default.
func TestASlowAnswerWithTheOtherFaultsOff(t *testing.T) {
	cfg, err := providerConfig(env(map[string]string{"PROVIDER_FAULTS": "off", "PROVIDER_SLOW_RATE": "1"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SlowRate != 1 || cfg.SlowDelay != provider.DefaultConfig().SlowDelay || cfg.SlowDelay == 0 {
		t.Errorf("slow rate %v and a slow answer of %v", cfg.SlowRate, cfg.SlowDelay)
	}
}

// One roll of the dice decides between a 429, a retryable and a permanent
// error. Rates that add up to more than 1 would leave the last one out.
func TestRatesThatAddUpToMoreThanOneAreRefused(t *testing.T) {
	_, err := providerConfig(env(map[string]string{"PROVIDER_RETRYABLE_RATE": "1", "PROVIDER_PERMANENT_RATE": "0.5"}))
	if err == nil || !strings.Contains(err.Error(), "PROVIDER_PERMANENT_RATE") {
		t.Errorf("a retryable rate of 1 and a permanent rate of 0.5: %v, want an error that names the settings", err)
	}
	if _, err := providerConfig(env(map[string]string{"PROVIDER_FAULTS": "off", "PROVIDER_RETRYABLE_RATE": "0.5", "PROVIDER_PERMANENT_RATE": "0.5"})); err != nil {
		t.Errorf("rates that add up to exactly 1: %v", err)
	}
}

// A provider that is told to stop lets the answer it is working on finish.
// The answer here is a slow one, of five and a half seconds, so that the
// stop surely comes while it is on its way: with the 20 ms of an ordinary
// answer the test saw the answer before the stop when the machine was busy.
// The stop comes as soon as the request is in the record, which the
// provider writes before it takes that time.
func TestTheProviderLetsAnAnswerFinishWhenItStops(t *testing.T) {
	stopGrace = 15 * time.Second
	t.Cleanup(func() { stopGrace = 5 * time.Second })
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	database := testdb.New(t)
	var out lines
	served := make(chan error, 1)
	go func() {
		served <- run(ctx, []string{"provider"}, env(map[string]string{
			"PROVIDER_DATABASE_URL": database,
			"PROVIDER_ADDR":         "127.0.0.1:0",
			// No fault but this one: every answer is a slow one.
			"PROVIDER_FAULTS":    "off",
			"PROVIDER_SLOW_RATE": "1",
		}), &out)
	}()
	var address string
	for deadline := time.Now().Add(10 * time.Second); address == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if line, _, found := strings.Cut(out.String(), "\n"); found {
			address = strings.TrimPrefix(line, "provider: listening on ")
		}
	}
	if address == "" {
		t.Fatal("the provider did not say where it listens")
	}

	type answer struct {
		status int
		err    error
	}
	answered := make(chan answer, 1)
	go func() {
		request, err := http.NewRequest(http.MethodPost, "http://"+address+"/v1/messages",
			strings.NewReader(`{"channel": "sms", "address": "905321110001", "text": "hello"}`))
		if err != nil {
			answered <- answer{0, err}
			return
		}
		request.Header.Set("Idempotency-Key", "k1")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			answered <- answer{0, err}
			return
		}
		_ = response.Body.Close()
		answered <- answer{response.StatusCode, nil}
	}()

	conn := testdb.Connect(t, database)
	recorded := false
	for deadline := time.Now().Add(10 * time.Second); !recorded && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if err := conn.QueryRow(ctx, "select exists (select 1 from requests)").Scan(&recorded); err != nil {
			t.Fatal(err)
		}
	}
	if !recorded {
		t.Fatal("the request did not reach the record")
	}
	select {
	case got := <-answered:
		t.Fatalf("the answer was there before the stop, so the test shows nothing: %+v", got)
	default:
	}
	stop()
	select {
	case got := <-answered:
		if got.err != nil || got.status != http.StatusOK {
			t.Errorf("the answer that was on its way when the provider stopped: status %d, %v; want 200", got.status, got.err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no answer")
	}
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the provider ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the provider did not stop")
	}
}

// stage is what a worker needs around it: a migrated database with one
// customer who can be reached on both channels, a virtual host of the broker,
// and a provider without faults on a database of its own.
type stage struct {
	t      *testing.T
	conn   *pgx.Conn     // the database of the application
	record *pgxpool.Pool // the database of the provider
	vhost  string
	env    map[string]string
}

func newStage(t *testing.T) *stage {
	t.Helper()
	ctx := context.Background()
	database := testdb.New(t)
	s := &stage{t: t, conn: testdb.Connect(t, database), vhost: testbroker.New(t)}
	if err := store.Migrate(ctx, s.conn); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email) values (1, 'Test', '1990-01-01', 'tr', 'standard', '905321110001', 'one@example.com')",
		"insert into channel_consents (channel, address, allowed) values ('sms', '905321110001', true), ('email', 'one@example.com', true)",
	} {
		if _, err := s.conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if s.record, err = pgxpool.New(ctx, testdb.New(t)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.record.Close)
	if err := provider.CreateSchema(ctx, s.record); err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(provider.New(s.record, provider.Config{Limit: 100, RetryAfter: provider.RetryAfterSeconds}))
	t.Cleanup(web.Close)
	claude := httptest.NewServer(mockclaude.Handler(mockclaude.Marketing))
	t.Cleanup(claude.Close)
	s.env = map[string]string{"DATABASE_URL": database, "AMQP_URL": s.vhost, "PROVIDER_URL": web.URL, "LLM_MOCK_URL": claude.URL, "WORKER_ADDR": "127.0.0.1:0"}
	return s
}

// work starts the worker and waits until it says that it runs. It returns
// what the worker writes, what it ends with, and the way to stop it.
func (s *stage) work() (out *lines, served chan error, stop context.CancelFunc) {
	s.t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	s.t.Cleanup(stop)
	out = &lines{}
	served = make(chan error, 1)
	go func() { served <- run(ctx, []string{"worker"}, env(s.env), out) }()
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(out.String(), "the worker runs"); time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-served:
			s.t.Fatalf("the worker ended before it ran: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("the worker did not say that it runs: %q", out.String())
		}
	}
	return out, served, stop
}

// approve does the last step of an approval, the only one there is so far:
// a row and its message for each of the customer's two addresses.
func (s *stage) approve() (campaign int64) {
	s.t.Helper()
	ctx := context.Background()
	if err := s.conn.QueryRow(ctx, "insert into campaigns (brief, status) values ('brief', 'draft') returning id").Scan(&campaign); err != nil {
		s.t.Fatal(err)
	}
	tx, err := s.conn.Begin(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	recipients := []delivery.Recipient{
		{CustomerID: 1, Channel: "sms", Address: "905321110001", Body: "hello"},
		{CustomerID: 1, Channel: "email", Address: "one@example.com", Subject: "Offer", Body: "hello"},
	}
	if err := delivery.Enqueue(ctx, tx, campaign, recipients, time.Now()); err != nil {
		s.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		s.t.Fatal(err)
	}
	return campaign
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
	oldSettle := settleWait
	t.Cleanup(func() { settleWait = oldSettle })
	settleWait = 0
	var out strings.Builder
	err = run(ctx, []string{"reconcile", fmt.Sprint(campaign)}, env(s.env), &out)
	if said := out.String(); err == nil || !strings.Contains(err.Error(), "do not agree") || strings.Count(said, "WRONG") != 1 || !strings.Contains(said, `"by-hand" was accepted for an address of the campaign`) || strings.Contains(said, "905321110001") {
		t.Errorf("%v\n%s", err, said)
	}
}

// The worker as compose runs it, from the approval of a campaign to the
// record of the provider: the rows and their messages are written in one
// transaction, the relay publishes the messages, the consumers call the
// provider, and each row ends as sent, with one accepted request under its
// id.
func TestTheWorkerSendsWhatIsApproved(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	out, served, stop := s.work()
	campaign := s.approve()

	sent := 0
	for deadline := time.Now().Add(20 * time.Second); sent != 2 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if err := s.conn.QueryRow(ctx, "select count(*) from deliveries where campaign_id = $1 and state = 'sent' and attempts = 1", campaign).Scan(&sent); err != nil {
			t.Fatal(err)
		}
	}
	if sent != 2 {
		t.Fatalf("%d of two rows are sent; the worker wrote: %s", sent, out.String())
	}
	rows, err := s.conn.Query(ctx, "select id::text from deliveries where campaign_id = $1", campaign)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		var accepted, all int
		if err := s.record.QueryRow(ctx, "select count(*) filter (where result = 'accepted'), count(*) from requests where key = $1", id).Scan(&accepted, &all); err != nil {
			t.Fatal(err)
		}
		if accepted != 1 || all != 1 {
			t.Errorf("the provider has %d requests under the id %s, %d of them accepted; want one accepted", all, id, accepted)
		}
	}

	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the worker ended with %v, want no error after a stop", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the worker did not stop")
	}
}

// The commands for whoever runs the system, each from its arguments to what it
// changes: the dead rows of a campaign go out again while a worker runs, and
// the campaign is completed by that worker's sweeper. The messages the broker
// lost are asked for again, and a consent is taken back.
func TestTheCommandsThatRepair(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	campaign := s.approve()
	number := fmt.Sprint(campaign)
	do := func(args ...string) string {
		t.Helper()
		var out strings.Builder
		if err := run(ctx, args, env(s.env), &out); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out.String()
	}
	// The queues are there before the first command that clears one.
	_, _, stop := s.work()
	stop()

	// Both rows are dead, and their first messages were published long ago.
	for _, sql := range []string{
		"update outbox set published_at = now()",
		"update deliveries set state = 'dead', attempts = 6, attempt_no = 6, finished_at = now()",
		"update campaigns set status = 'completed'",
	} {
		if _, err := s.conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// The message of a dead row lies in its queue, and says nothing any more
	// once the row is back.
	ch, err := testbroker.Dial(t, s.vhost).Channel()
	if err != nil {
		t.Fatal(err)
	}
	var sms string
	if err := s.conn.QueryRow(ctx, "select id::text from deliveries where channel = 'sms'").Scan(&sms); err != nil {
		t.Fatal(err)
	}
	if err := ch.PublishWithContext(ctx, "notifications.dlx", "dlq.sms", true, false, amqp.Publishing{Body: []byte(`{"delivery_id": "` + sms + `", "attempt_no": 6}`)}); err != nil {
		t.Fatal(err)
	}
	depth := func() int {
		q, err := ch.QueueDeclarePassive("dlq.sms", true, false, false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		return q.Messages
	}
	for deadline := time.Now().Add(5 * time.Second); depth() != 1 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
	if said := do("dlq-redrive", number); !strings.Contains(said, "1 SMS and 1 e-mails back in the queue") || !strings.Contains(said, "dlq.sms dropped 1") || !strings.Contains(said, "dlq.email dropped 0") {
		t.Errorf("dlq-redrive said %q", said)
	}
	if n := depth(); n != 0 {
		t.Errorf("%d messages are left in the dead letter queue", n)
	}
	// The messages of the redrive are lost, and asked for again.
	if _, err := s.conn.Exec(ctx, "update outbox set published_at = now()"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.conn.Exec(ctx, "update deliveries set next_attempt_at = now() - interval '10 minutes'"); err != nil {
		t.Fatal(err)
	}
	if said := do("republish-overdue", number, "300"); !strings.Contains(said, "1 SMS and 1 e-mails, due for more than 300 seconds") {
		t.Errorf("republish-overdue said %q", said)
	}
	if said := do("withdraw-consent", " One@Example.com "); !strings.Contains(said, "no e-mail goes to that address any more; it belongs to 1 customers") || strings.Contains(strings.ToLower(said), "example") {
		t.Errorf("withdraw-consent said %q", said)
	}
	if said := do("withdraw-consent", "0532 111 99 99"); !strings.Contains(said, "no SMS goes to that address any more; it belongs to 0 customers") {
		t.Errorf("withdraw-consent for an address that nobody has said %q", said)
	}
	var allowed bool
	if err := s.conn.QueryRow(ctx, "select allowed from channel_consents where channel = 'sms' and address = '905321119999'").Scan(&allowed); err != nil || allowed {
		t.Errorf("the consent for that address is %v, %v; want it written down as taken back", allowed, err)
	}

	out, _, _ := s.work()
	var states, status string
	for deadline := time.Now().Add(20 * time.Second); status != "completed" && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if err := s.conn.QueryRow(ctx, "select (select string_agg(state, ' ' order by channel desc) from deliveries), status from campaigns where id = $1", campaign).Scan(&states, &status); err != nil {
			t.Fatal(err)
		}
	}
	if states != "sent skipped" || status != "completed" {
		t.Errorf("the SMS and the e-mail are %s, and the campaign is %s; the worker wrote: %s", states, status, out.String())
	}
}

// A broker takes the connection and then says nothing. The rows are back, and
// the command does not wait for it longer than for its own time.
func TestARedriveGivesUpOnASilentBroker(t *testing.T) {
	s := newStage(t)
	campaign := s.approve()
	address, deaf, hangUp := testbroker.Deaf(t, s.vhost)
	defer hangUp()
	deaf.Store(true)
	s.env["AMQP_URL"] = address
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	began := time.Now()
	err := run(ctx, []string{"dlq-redrive", fmt.Sprint(campaign)}, env(s.env), io.Discard)
	if took := time.Since(began); err == nil || !strings.Contains(err.Error(), "the rows are back") || !strings.Contains(err.Error(), "the broker does not answer") || took > 10*time.Second {
		t.Errorf("%v after %v", err, took)
	}
}

// Somebody stops the command while it clears a long queue. It ends in order:
// the clearing is over before the connection it uses is closed, which the
// race detector watches, and the broker is not blamed. The test is the Go
// reviewer's.
func TestAStopWhileTheQueuesAreCleared(t *testing.T) {
	s := newStage(t)
	campaign := s.approve()
	_, served, stop := s.work() // declares the queues
	stop()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	ch, err := testbroker.Dial(t, s.vhost).Channel()
	if err != nil {
		t.Fatal(err)
	}
	const messages = 3000
	body := []byte(`{"delivery_id":"00000000-0000-4000-8000-000000000000","attempt_no":1}`)
	for range messages {
		if err := ch.PublishWithContext(context.Background(), "notifications.dlx", "dlq.sms", true, false, amqp.Publishing{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	left := func() int {
		q, err := ch.QueueDeclarePassive("dlq.sms", true, false, false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		return q.Messages
	}
	for deadline := time.Now().Add(20 * time.Second); left() != messages && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- run(ctx, []string{"dlq-redrive", fmt.Sprint(campaign)}, env(s.env), io.Discard) }()
	for deadline := time.Now().Add(20 * time.Second); left() == messages && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	cancel() // it is clearing now
	if err := <-ended; !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "the broker does not answer") {
		t.Errorf("a stop while the broker answers: %v", err)
	}
	if n := left(); n == 0 {
		t.Error("the queue was cleared to its end, so nothing was stopped")
	}
}

// What a command cannot do it says, and changes nothing.
func TestTheCommandsThatRepairRefuse(t *testing.T) {
	s := newStage(t)
	for what, c := range map[string]struct {
		args  []string
		usage bool
		says  string
	}{
		"no campaign":              {[]string{"dlq-redrive"}, true, ""},
		"one that is no number":    {[]string{"dlq-redrive", "x"}, true, "no number of a campaign"},
		"one below one":            {[]string{"republish-overdue", "0", "300"}, true, "no number of a campaign"},
		"no seconds":               {[]string{"republish-overdue", "1"}, true, ""},
		"seconds that are none":    {[]string{"republish-overdue", "1", "0"}, true, "no number of seconds"},
		"a campaign that is gone":  {[]string{"dlq-redrive", "999"}, false, "there is no such campaign"},
		"and to ask again for one": {[]string{"republish-overdue", "999", "300"}, false, "there is no such campaign"},
		"no address":               {[]string{"withdraw-consent"}, true, ""},
		"an empty one":             {[]string{"withdraw-consent", ""}, true, ""},
		"too many seconds":         {[]string{"republish-overdue", "1", "1000001"}, true, "from 1 to 1000000"},
		"an address that is none":  {[]string{"withdraw-consent", "12"}, false, "no e-mail address and no phone number"},
	} {
		err := run(context.Background(), c.args, env(s.env), io.Discard)
		if err == nil || errors.Is(err, errUsage) != c.usage || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Without a broker the rows are back, and the command says what is left to do.
	campaign := s.approve()
	if _, err := s.conn.Exec(context.Background(), "update deliveries set state = 'dead', attempts = 6, attempt_no = 6, finished_at = now()"); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{"DATABASE_URL": s.env["DATABASE_URL"], "AMQP_URL": "amqp://guest:guest@127.0.0.1:1/"}
	var out strings.Builder
	err := run(context.Background(), []string{"dlq-redrive", fmt.Sprint(campaign)}, env(settings), &out)
	if err == nil || !strings.Contains(err.Error(), "the rows are back") || !strings.Contains(out.String(), "1 SMS and 1 e-mails") {
		t.Errorf("%v, %q", err, out.String())
	}
	delete(settings, "AMQP_URL")
	if err := run(context.Background(), []string{"dlq-redrive", fmt.Sprint(campaign)}, env(settings), io.Discard); err == nil || !strings.Contains(err.Error(), "AMQP_URL is not set") {
		t.Errorf("without the address of a broker: %v", err)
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

// The provider makes the login that may only read its record, with the
// password it is given.
func TestTheProviderLetsItsReaderIn(t *testing.T) {
	database := testdb.New(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	out, served := &lines{}, make(chan error, 1)
	go func() {
		served <- run(ctx, []string{"provider"}, env(map[string]string{
			"PROVIDER_DATABASE_URL": database, "PROVIDER_ADDR": "127.0.0.1:0", "PROVIDER_FAULTS": "off",
			"PROVIDER_READER_PASSWORD": "from-the-environment",
		}), out)
	}()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(out.String(), "listening on"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the provider did not start: %s", out.String())
		}
	}
	at, err := url.Parse(database)
	if err != nil {
		t.Fatal(err)
	}
	at.User = url.UserPassword(provider.Reader, "from-the-environment")
	reader, err := pgx.Connect(ctx, at.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Exec(ctx, "select count(*) from requests"); err != nil {
		t.Error(err)
	}
	if err := reader.Close(ctx); err != nil {
		t.Error(err)
	}
	stop()
	if err := <-served; err != nil {
		t.Error(err)
	}
}

// address returns where a worker says that it listens.
func (s *stage) address(out *lines) string {
	s.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, rest, found := strings.Cut(out.String(), "worker: listening on "); found {
			if at, _, whole := strings.Cut(rest, "\n"); whole {
				return "http://" + at
			}
		}
	}
	s.t.Fatalf("the worker did not say where it listens: %q", out.String())
	return ""
}

// fetch returns the status and the body of a GET.
func fetch(t *testing.T, url string) (int, string) {
	t.Helper()
	response, err := http.Get(url) //nolint:gosec // an address of this test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

// A worker answers whether it is up, and tells the numbers that only it has:
// what the provider said to it and how deep the dead letter queues are. A
// queue that is gone takes its own number away and not the others, and does
// not disturb the sending.
func TestAWorkerTellsItsNumbers(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	out, served, stop := s.work()
	at := s.address(out)
	settings := map[string]string{"WORKER_URL": at}
	if err := run(ctx, []string{"worker-health"}, env(settings), io.Discard); err != nil {
		t.Errorf("worker-health: %v", err)
	}
	campaign := s.approve()
	sent := func() (n int) {
		if err := s.conn.QueryRow(ctx, "select count(*) from deliveries where campaign_id = $1 and state = 'sent'", campaign).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for deadline := time.Now().Add(20 * time.Second); sent() != 2 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	conn := testbroker.Dial(t, s.vhost)
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.PublishWithContext(ctx, "notifications.dlx", "dlq.sms", true, false, amqp.Publishing{Body: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`scc_provider_answers_total{channel="sms",kind="accepted"} 1`, `scc_provider_answers_total{channel="email",kind="accepted"} 1`,
		"# TYPE scc_provider_answers_total counter", "scc_early_messages_total 0",
		`scc_dead_letter_queue_messages{channel="sms"} 1`, `scc_dead_letter_queue_messages{channel="email"} 0`,
	}
	var status int
	var body string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if status, body = fetch(t, at+"/metrics"); strings.Contains(body, want[4]) {
			break
		}
	}
	for _, line := range want {
		if status != http.StatusOK || !strings.Contains(body, line+"\n") {
			t.Errorf("status %d, and no line %q in:\n%s", status, line, body)
		}
	}

	if _, err := ch.QueueDelete("dlq.sms", false, false, false); err != nil {
		t.Fatal(err)
	}
	status, body = fetch(t, at+"/metrics")
	if status != http.StatusOK || strings.Contains(body, `scc_dead_letter_queue_messages{channel="sms"}`) || !strings.Contains(body, want[5]) || !strings.Contains(body, want[0]) || !strings.Contains(out.String(), "the depth of the dead letter queues is not known") {
		t.Errorf("with a queue that is gone: status %d\n%s", status, body)
	}
	if status, _ := fetch(t, at+"/healthz"); status != http.StatusOK {
		t.Errorf("healthz answers %d", status)
	}
	select {
	case err := <-served:
		t.Fatalf("the worker ended: %v", err)
	default:
	}
	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the worker ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the worker did not stop")
	}
	if err := run(ctx, []string{"worker-health"}, env(settings), io.Discard); err == nil {
		t.Error("a worker that is gone is healthy")
	}
}

// A message that comes before its row is due is counted, and the count is told.
func TestAWorkerTellsHowOftenItWasEarly(t *testing.T) {
	s := newStage(t)
	campaign := s.approve()
	if _, err := s.conn.Exec(context.Background(), "update deliveries set next_attempt_at = now() + interval '4 seconds' where campaign_id = $1", campaign); err != nil {
		t.Fatal(err)
	}
	out, served, stop := s.work()
	defer stop()
	at := s.address(out)
	body := ""
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, body = fetch(t, at+"/metrics"); strings.Contains(body, "scc_early_messages_total 2\n") {
			break
		}
	}
	if !strings.Contains(body, "scc_early_messages_total 2\n") {
		t.Errorf("two messages were early, and the worker tells\n%s", body)
	}
	stop()
	if err := <-served; err != nil {
		t.Errorf("the worker ended with %v", err)
	}
}

// A broker that takes a connection and then says nothing costs the numbers of
// a worker one line, and not all of them.
func TestTheNumbersDoNotWaitForASilentBroker(t *testing.T) {
	s := newStage(t)
	address, deaf, hangUp := testbroker.Deaf(t, s.vhost)
	defer hangUp()
	s.env["AMQP_URL"] = address
	out, served, stop := s.work()
	defer stop()
	at := s.address(out)
	deaf.Store(true)
	time.Sleep(100 * time.Millisecond)
	began := time.Now()
	status, body := fetch(t, at+"/metrics")
	if took := time.Since(began); took > 6*time.Second || status != http.StatusOK ||
		!strings.Contains(body, "scc_early_messages_total 0\n") || strings.Contains(body, "scc_dead_letter_queue_messages{") {
		t.Errorf("after %v: status %d\n%s", took, status, body)
	}
	hangUp()
	stop()
	if err := <-served; err == nil {
		t.Log("the worker ended in order although its broker was gone")
	}
}

// A worker whose address is taken does not run without its health.
func TestAWorkerWithoutAnAddress(t *testing.T) {
	s := newStage(t)
	taken, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // closed below
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	s.env["WORKER_ADDR"] = taken.Addr().String()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := run(ctx, []string{"worker"}, env(s.env), io.Discard); err == nil || !strings.Contains(err.Error(), "listen on") {
		t.Errorf("the worker ended with %v", err)
	}
}

// When one half of the worker cannot go on, the whole worker ends, with the
// error of that half, and without waiting for the other one longer than it
// has to. Here a queue loses its binding, and the relay gets a message back.
func TestTheWorkerEndsWhenItsRelayCannotGoOn(t *testing.T) {
	s := newStage(t)
	out, served, _ := s.work()
	ch, err := testbroker.Dial(t, s.vhost).Channel()
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.QueueUnbind("send.sms", "send.sms", "notifications", nil); err != nil {
		t.Fatal(err)
	}
	s.approve()
	select {
	case err := <-served:
		if err == nil || !strings.Contains(err.Error(), "the relay: ") || !strings.Contains(err.Error(), "send.sms") {
			t.Errorf("the worker ended with %v, want the error of its relay about the key without a queue", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("the worker did not end; it wrote: %s", out.String())
	}
	if said := out.String(); strings.Contains(said, "one of its parts has not stopped") {
		t.Errorf("the consumers were not stopped when the relay ended: %s", said)
	}
}

// The other half: the consumers cannot go on, because a queue they read is
// gone, and the relay is well. The worker ends with the error of its
// consumers; a worker that went on would publish and send nothing.
func TestTheWorkerEndsWhenItsConsumersCannotGoOn(t *testing.T) {
	s := newStage(t)
	out, served, _ := s.work()
	ch, err := testbroker.Dial(t, s.vhost).Channel()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ch.QueueDelete("retry.email", false, false, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-served:
		if err == nil || !strings.Contains(err.Error(), "the consumers: ") || !strings.Contains(err.Error(), "retry.email") {
			t.Errorf("the worker ended with %v, want the error of its consumers about the queue", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("the worker did not end; it wrote: %s", out.String())
	}
	if said := out.String(); strings.Contains(said, "one of its parts has not stopped") {
		t.Errorf("the relay was not stopped when the consumers ended: %s", said)
	}
}

// The result of a call cannot be written, because somebody else holds the
// rows, and the worker is told to stop. It ends all the same: the write that
// is stuck is left behind after the time the calls on their way get, and the
// pool is not waited for until that write gives its connection back. The
// test is the Go reviewer's.
func TestAStuckWriteDoesNotKeepTheWorkerAlive(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	entered, release := make(chan struct{}, 10), make(chan struct{})
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
	}))
	t.Cleanup(web.Close)
	s.env["PROVIDER_URL"] = web.URL
	_, served, stop := s.work()
	s.approve()
	for range 2 { // both calls are on their way, both rows are claimed
		select {
		case <-entered:
		case <-time.After(20 * time.Second):
			t.Fatal("the provider was not called")
		}
	}
	tx, err := s.conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "select id from deliveries for update"); err != nil {
		t.Fatal(err)
	}
	close(release) // the answers arrive, and the results wait for the locks
	time.Sleep(500 * time.Millisecond)
	stopped := time.Now()
	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the worker ended with %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the worker did not end")
	}
	// Six seconds for the calls on their way, and two for the pool. A pool
	// that is waited for without a limit comes back when the write that is
	// stuck has run into the limit of its second try, ten and a half
	// seconds after the stop: later than compose waits before it kills.
	if took := time.Since(stopped); took < 6*time.Second || took > 9500*time.Millisecond {
		t.Errorf("the worker ended %v after the stop, want after the six seconds of the calls and within two more", took)
	}
}

// The broker stops reading, and the worker is told to stop. Everything it
// would say to the broker now waits: the relay is in the middle of a write
// of more than the connection takes, the consumers wait for the answer to
// their cancelling, and the closing of each connection for an answer too.
// The worker ends all the same, twelve seconds after the stop at the
// latest, and says that it left something behind.
func TestTheWorkerStopsAlthoughTheBrokerNoLongerAnswers(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	address, deaf, hangUp := testbroker.Deaf(t, s.vhost)
	// The stand-in hangs up before anything else of the test is taken away.
	defer hangUp()
	s.env["AMQP_URL"] = address
	out, served, stop := s.work()
	campaign := s.approve()
	sent := 0
	for deadline := time.Now().Add(20 * time.Second); sent != 2 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if err := s.conn.QueryRow(ctx, "select count(*) from deliveries where campaign_id = $1 and state = 'sent'", campaign).Scan(&sent); err != nil {
			t.Fatal(err)
		}
	}
	if sent != 2 {
		t.Fatalf("%d of two rows are sent before the broker goes deaf", sent)
	}
	deaf.Store(true)
	time.Sleep(100 * time.Millisecond)
	// Sixteen messages of a megabyte each: more than the buffers between the
	// worker and the stand-in hold, so the relay's write waits.
	if _, err := s.conn.Exec(ctx,
		`insert into outbox (delivery_id, exchange, routing_key, payload)
		 select d.id, 'notifications', 'send.sms', jsonb_build_object('pad', repeat('x', 1048576))
		 from deliveries d, generate_series(1, 16) where d.campaign_id = $1 and d.channel = 'sms'`, campaign); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second) // the relay has found the rows and is in its write
	stopped := time.Now()
	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the worker ended with %v, want no error after a stop", err)
		}
		// Eight seconds for both halves from the stop on, and two for each
		// of the two connections. A worker that first waited for one half
		// to end by itself would take the ten seconds of the relay's write
		// on top of that.
		if took := time.Since(stopped); took > 14*time.Second {
			t.Errorf("the worker ended %v after the stop, want within twelve seconds", took)
		}
	case <-time.After(25 * time.Second):
		t.Fatalf("the worker did not end %v after the stop; it wrote: %s", time.Since(stopped), out.String())
	}
	if said := out.String(); !strings.Contains(said, "one of its parts has not stopped") {
		t.Errorf("the worker did not say that it left its consumers behind: %s", said)
	}
}

// serve starts the API on a port of the system's choice and returns its
// address, what it ends with, and the way to stop it.
func (s *stage) serve() (address string, served chan error, stop context.CancelFunc) {
	s.t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	s.t.Cleanup(stop)
	settings := map[string]string{"API_ADDR": "127.0.0.1:0"}
	for name, value := range s.env {
		settings[name] = value
	}
	out := &lines{}
	served = make(chan error, 1)
	go func() { served <- run(ctx, []string{"api"}, env(settings), out) }()
	for deadline := time.Now().Add(30 * time.Second); address == ""; time.Sleep(20 * time.Millisecond) {
		if line, _, found := strings.Cut(out.String(), "\n"); found {
			address = strings.TrimPrefix(line, "api: listening on ")
		}
		select {
		case err := <-served:
			s.t.Fatalf("the API ended before it served: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			s.t.Fatal("the API did not say where it listens")
		}
	}
	return "http://" + address, served, stop
}

// ask makes a request to the API and returns the status and the body.
func ask(t *testing.T, method, address, body string) (int, map[string]any) {
	t.Helper()
	request, err := http.NewRequest(method, address, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	var answer map[string]any
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		t.Fatalf("%s %s: status %d, and an answer that is not JSON: %v", method, address, response.StatusCode, err)
	}
	return response.StatusCode, answer
}

// The brief that the task itself gives, word for word, from the brief to the
// provider. It has to be read as it is meant: a cart that was left in the last
// thirty days, and one city, with nothing to ask and nothing to warn about.
func TestTheBriefOfTheTask(t *testing.T) {
	const brief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."
	ctx := context.Background()
	s := newStage(t)
	for _, sql := range []string{
		`insert into customers (id, first_name, last_name, birth_date, language, loyalty_tier, city, phone, email) values
		   (2, 'Ada', 'Meant',     '1990-01-01', 'tr', 'gold', 'İstanbul', '905321110002', 'two@example.com'),
		   (3, 'Can', 'Bought',    '1990-01-01', 'tr', 'gold', 'İstanbul', '905321110003', 'three@example.com'),
		   (4, 'Ece', 'Elsewhere', '1990-01-01', 'tr', 'gold', 'Ankara',   '905321110004', 'four@example.com'),
		   (5, 'Efe', 'Long ago',  '1990-01-01', 'tr', 'gold', 'İstanbul', '905321110005', 'five@example.com'),
		   (6, 'Gül', 'No cart',   '1990-01-01', 'tr', 'gold', 'İstanbul', '905321110006', 'six@example.com')`,
		"insert into channel_consents (channel, address, allowed) select 'sms', phone, true from customers where id > 1 union all select 'email', email, true from customers where id > 1",
		`insert into customer_events (customer_id, type, category, amount_try, occurred_at) values
		   (2, 'cart_add', 'giyim', null, now() - interval '5 days'),
		   (3, 'cart_add', 'giyim', null, now() - interval '5 days'), (3, 'purchase', 'giyim', 100, now() - interval '4 days'),
		   (4, 'cart_add', 'giyim', null, now() - interval '5 days'),
		   (5, 'cart_add', 'giyim', null, now() - interval '45 days'),
		   (6, 'visit', null, null, now() - interval '5 days')`,
	} {
		if _, err := s.conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	api, _, _ := s.serve()
	s.work()
	do := func(method, path, body string, want int) map[string]any {
		t.Helper()
		status, answer := ask(t, method, api+path, body)
		if status != want {
			t.Fatalf("%s %s: status %d, %v", method, path, status, answer)
		}
		return answer
	}
	encoded, err := json.Marshal(map[string]string{"brief": brief})
	if err != nil {
		t.Fatal(err)
	}
	do("POST", "/api/campaigns", string(encoded), http.StatusCreated)
	read := do("POST", "/api/campaigns/1/audience", `{}`, http.StatusOK)
	if warnings, _ := read["warnings"].([]any); read["outcome"] != "ready" || len(warnings) != 0 {
		t.Errorf("the brief is %v, with the warnings %v and the rule\n%v", read["outcome"], warnings, read["rule"])
	}
	if offer, _ := read["offer"].(map[string]any); offer["discount"] != "%30 indirim" {
		t.Errorf("the offer is %v", offer)
	}
	for _, channel := range []string{"sms", "email"} {
		stream, err := http.Post(api+"/api/campaigns/1/content/"+channel+"/generate", "application/json", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		written, err := io.ReadAll(stream.Body)
		_ = stream.Body.Close()
		if err != nil || !strings.Contains(string(written), `"outcome":"ready"`) || !strings.Contains(string(written), "%30 indirim") {
			t.Fatalf("the text for %s: %s, %v", channel, written, err)
		}
	}
	review := do("POST", "/api/campaigns/1/review", `{}`, http.StatusCreated)
	if asked, _ := review["to_accept"].([]any); len(asked) != 0 {
		t.Errorf("the review asks to accept %v", asked)
	}
	do("POST", "/api/campaigns/1/approve", fmt.Sprintf(`{"review": %v}`, review["id"]), http.StatusOK)
	var ended map[string]any
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if ended = do("GET", "/api/campaigns/1", "", http.StatusOK); ended["status"] == "completed" {
			break
		}
	}
	var who string
	if err := s.conn.QueryRow(ctx, "select string_agg(channel || ' ' || customer_id || ' ' || state, ', ' order by channel) from deliveries").Scan(&who); err != nil {
		t.Fatal(err)
	}
	if ended["status"] != "completed" || who != "email 2 sent, sms 2 sent" {
		t.Errorf("the campaign is %v, and went to: %s; want customer 2 on both channels", ended["status"], who)
	}
}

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

// What a worker needs and does not have: it says so and ends, and compose
// starts it again.
func TestAWorkerThatCannotStart(t *testing.T) {
	database := testdb.New(t)
	all := map[string]string{
		"DATABASE_URL": database,
		"AMQP_URL":     testbroker.New(t),
		"PROVIDER_URL": "http://127.0.0.1:1",
	}
	with := func(name, value string) func(string) string {
		changed := map[string]string{}
		for k, v := range all {
			changed[k] = v
		}
		changed[name] = value
		return env(changed)
	}
	for what, c := range map[string]struct {
		env  func(string) string
		says string
	}{
		"no database":              {with("DATABASE_URL", ""), "DATABASE_URL is not set"},
		"no broker":                {with("AMQP_URL", ""), "AMQP_URL is not set"},
		"no provider":              {with("PROVIDER_URL", ""), "PROVIDER_URL is not set"},
		"a database that is not":   {with("DATABASE_URL", "postgres://scc:scc@127.0.0.1:1/scc?sslmode=disable&connect_timeout=2"), "the database does not answer"},
		"a broker that is not":     {with("AMQP_URL", "amqp://guest:guest@127.0.0.1:1/"), "connect to the broker"},
		"a provider without a URL": {with("PROVIDER_URL", "provider:8080"), "the address of the provider"},
		"a rate of nothing":        {with("WORKER_SEND_RATE", "0"), "WORKER_SEND_RATE"},
		"a rate that is no number": {with("WORKER_RETRY_RATE", "NaN"), "WORKER_RETRY_RATE"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		var out bytes.Buffer
		err := run(ctx, []string{"worker"}, c.env, &out)
		cancel()
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: the worker ended with %v, want an error that says %q", what, err, c.says)
		}
	}
}

// The two rates can be set, and nothing has to be.
func TestTheRatesOfAWorker(t *testing.T) {
	cfg, err := workerConfig(env(nil))
	if err != nil || cfg.SendRate != 65 || cfg.RetryRate != 20 {
		t.Errorf("without a setting: %v and %v calls a second, %v; want 65 and 20", cfg.SendRate, cfg.RetryRate, err)
	}
	cfg, err = workerConfig(env(map[string]string{"WORKER_SEND_RATE": "30", "WORKER_RETRY_RATE": "7.5"}))
	if err != nil || cfg.SendRate != 30 || cfg.RetryRate != 7.5 {
		t.Errorf("with both set: %v and %v calls a second, %v", cfg.SendRate, cfg.RetryRate, err)
	}
}

// What `docker compose stop` sends is a SIGTERM. The binary has to turn it
// into the stop that the tests above make by hand, and end with 0: without
// that, the signal ends the process at once, in the middle of its answers.
// The provider runs in a process of its own here, this test binary started
// again, as in TestAFailureExitsWithOne.
func TestASIGTERMStopsTheProviderInOrder(t *testing.T) {
	if os.Getenv("SCC_TEST_MAIN") == "provider" {
		os.Args = []string{"scc", "provider"}
		main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestASIGTERMStopsTheProviderInOrder$")
	cmd.Env = append(os.Environ(),
		"SCC_TEST_MAIN=provider",
		"PROVIDER_DATABASE_URL="+testdb.New(t),
		"PROVIDER_ADDR=127.0.0.1:0",
		"PROVIDER_FAULTS=off",
	)
	var out lines
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(out.String(), "provider: listening on "); time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-ended:
			t.Fatalf("the provider ended before it served: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("the provider did not say where it listens: %q", out.String())
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("the provider ended with %v after a SIGTERM, want exit code 0", err)
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the provider did not end after a SIGTERM")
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

// Who answers is said by LLM_MODE and by nothing else. A key alone does
// not spend money, a real mode without a key does not become the mock, and
// the real key never goes to the mock. No request is made here.
func TestWhoAnswers(t *testing.T) {
	const mock = "http://127.0.0.1:1"
	for what, c := range map[string]struct {
		env              map[string]string
		key, address, as string
		says             string
	}{
		"nothing said":             {map[string]string{"LLM_MOCK_URL": mock}, "the-mock-needs-no-key", mock, "mock", ""},
		"mock":                     {map[string]string{"LLM_MODE": "mock", "LLM_MOCK_URL": mock}, "the-mock-needs-no-key", mock, "mock", ""},
		"mock, and there is a key": {map[string]string{"LLM_MODE": "mock", "LLM_MOCK_URL": mock, "ANTHROPIC_API_KEY": "a-key"}, "the-mock-needs-no-key", mock, "mock", ""},
		"only a key":               {map[string]string{"LLM_MOCK_URL": mock, "ANTHROPIC_API_KEY": "a-key"}, "the-mock-needs-no-key", mock, "mock", ""},
		"real":                     {map[string]string{"LLM_MODE": "real", "LLM_MOCK_URL": mock, "ANTHROPIC_API_KEY": "a-key"}, "a-key", "", "", ""},
		"real without a key":       {map[string]string{"LLM_MODE": "real", "LLM_MOCK_URL": mock}, "", "", "", "ANTHROPIC_API_KEY is not set"},
		"mock without an address":  {map[string]string{}, "", "", "", "LLM_MOCK_URL is not set"},
		"a mode that nobody knows": {map[string]string{"LLM_MODE": "Real", "ANTHROPIC_API_KEY": "a-key"}, "", "", "", "want mock or real"},
	} {
		key, address, as, err := llmSettings(env(c.env))
		if key != c.key || address != c.address || as != c.as || (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: key %q, address %q, name %q, %v", what, key, address, as, err)
		}
	}
	by, err := models(env(map[string]string{"LLM_MOCK_URL": mock}), nil)
	if err != nil || by.Reader.As != "mock" || by.Author.As != "mock" || !by.Reader.Free || by.Mode != (api.Mode{LLM: "mock"}) || by.Reader.Model == nil || by.Author.Model == nil {
		t.Errorf("the mock: %+v, %v", by, err)
	}
	by, err = models(env(map[string]string{"LLM_MODE": "real", "ANTHROPIC_API_KEY": "a-key"}), nil)
	if err != nil || by.Reader.As != "claude-opus-5-6" || by.Reader.Free || by.Reader.Config.Effort != "medium" || by.Author.As != "claude-sonnet-5-6" || by.Author.Config.Effort != "medium" || by.Mode != (api.Mode{LLM: "real", KeySet: true}) {
		t.Errorf("Claude: %+v, %v", by, err)
	}
	by, err = models(env(map[string]string{"LLM_MODE": "real", "ANTHROPIC_API_KEY": "a-key", "CLAUDE_AUDIENCE_MODEL": "another-model", "CLAUDE_AUDIENCE_EFFORT": "high", "CLAUDE_TEXT_MODEL": "a-third", "CLAUDE_TEXT_EFFORT": "low"}), nil)
	if err != nil || by.Reader.As != "another-model" || by.Reader.Config.Model != "another-model" || by.Reader.Config.Effort != "high" || by.Author.As != "a-third" || by.Author.Config.Model != "a-third" || by.Author.Config.Effort != "low" {
		t.Errorf("other models: %+v, %v", by, err)
	}
}

// The stand-in for Claude runs as a command of its own and answers the real
// client.
func TestTheMockOfClaudeServes(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	out := &lines{}
	served := make(chan error, 1)
	go func() {
		served <- run(ctx, []string{"llm-mock"}, env(map[string]string{"LLM_MOCK_ADDR": "127.0.0.1:0"}), out)
	}()
	var address string
	for deadline := time.Now().Add(10 * time.Second); address == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if line, _, found := strings.Cut(out.String(), "\n"); found {
			address = strings.TrimPrefix(line, "llm-mock: listening on ")
		}
	}
	by, err := models(env(map[string]string{"LLM_MOCK_URL": "http://" + address}), nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := audience.Understand(ctx, by.Reader.Model, by.Reader.Config, "Bursa'daki gold üyelerimize yazalım.", func(audience.Call) {})
	if err != nil || result.Outcome != audience.Ready {
		t.Errorf("a brief read by the mock at %q: %+v, %v", address, result, err)
	}
	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the mock ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the mock did not stop when its context ended")
	}
}
