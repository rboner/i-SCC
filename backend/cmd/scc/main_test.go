package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/provider"
	"github.com/rboner/i-SCC/backend/internal/seed"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestACallItCannotMakeSenseOfIsAUsageError(t *testing.T) {
	for _, args := range [][]string{
		nil, {"serve"}, {"migrate", "now"}, {"provider", "now"},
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
