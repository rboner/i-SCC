package main

import (
	"bytes"
	"context"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/provider"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// runningProvider is a provider that serves inside this test.
type runningProvider struct {
	t                 *testing.T
	address, database string
	stop              context.CancelFunc
	ended             chan error
}

// startProvider runs the provider as compose does, without faults and with the
// settings of a test on top, and returns when it says where it listens. A
// provider that is told to stop gets the grace to finish its answers.
func startProvider(t *testing.T, grace time.Duration, settings map[string]string) *runningProvider {
	t.Helper()
	stopGrace = grace
	t.Cleanup(func() { stopGrace = 5 * time.Second })
	values := map[string]string{
		"PROVIDER_DATABASE_URL": testdb.New(t),
		"PROVIDER_ADDR":         "127.0.0.1:0",
		"PROVIDER_FAULTS":       "off",
	}
	maps.Copy(values, settings)
	ctx, stop := context.WithCancel(context.Background())
	p := &runningProvider{t: t, database: values["PROVIDER_DATABASE_URL"], stop: stop, ended: make(chan error, 1)}
	var out lines
	go func() {
		p.ended <- run(ctx, []string{"provider"}, env(values), &out)
		close(p.ended)
	}()
	// The provider has to be gone before stopGrace changes back.
	t.Cleanup(func() {
		stop()
		for range p.ended {
		}
	})
	p.address = listeningAt(t, &out, p.ended)
	return p
}

// listeningAt waits until a provider has written where it listens. The system
// chooses the port, and the first line says which it is.
func listeningAt(t *testing.T, out *lines, ended <-chan error) string {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if line, _, found := strings.Cut(out.String(), "\n"); found {
			return strings.TrimPrefix(line, "provider: listening on ")
		}
		select {
		case err := <-ended:
			t.Fatalf("the provider ended before it served: %v", err)
		default:
		}
	}
	t.Fatalf("the provider did not say where it listens: %q", out.String())
	return ""
}

// command runs another command of scc against the provider.
func (p *runningProvider) command(args ...string) error {
	var discard bytes.Buffer
	return run(context.Background(), args, env(map[string]string{"PROVIDER_URL": "http://" + p.address}), &discard)
}

func (p *runningProvider) mustCommand(args ...string) {
	p.t.Helper()
	if err := p.command(args...); err != nil {
		p.t.Fatalf("scc %s: %v", strings.Join(args, " "), err)
	}
}

// send sends an SMS and returns the status of the answer.
func (p *runningProvider) send(key string) (int, error) {
	request, err := http.NewRequest(http.MethodPost, "http://"+p.address+"/v1/messages",
		strings.NewReader(`{"channel": "sms", "address": "905321110001", "text": "hello"}`))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Idempotency-Key", key)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, err
	}
	return response.StatusCode, response.Body.Close()
}

func (p *runningProvider) expect(what, key string, want int) {
	p.t.Helper()
	if status, err := p.send(key); err != nil || status != want {
		p.t.Errorf("%s: status %d, %v; want %d", what, status, err, want)
	}
}

// endsWell waits for the end of the provider, which must not be an error.
func (p *runningProvider) endsWell() {
	p.t.Helper()
	select {
	case err := <-p.ended:
		if err != nil {
			p.t.Errorf("the provider ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		p.t.Fatal("the provider did not stop")
	}
}

// waitForARequest waits until a request is in the record.
func (p *runningProvider) waitForARequest() {
	p.t.Helper()
	conn := testdb.Connect(p.t, p.database)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		var recorded bool
		if err := conn.QueryRow(context.Background(), "select exists (select 1 from requests)").Scan(&recorded); err != nil {
			p.t.Fatal(err)
		}
		if recorded {
			return
		}
	}
	p.t.Fatal("the request did not reach the record")
}

// The provider as compose runs it, and the commands that `make outage` and
// the healthcheck of its container use.
func TestTheProviderServesAndTakesItsCommands(t *testing.T) {
	p := startProvider(t, 200*time.Millisecond, nil)
	p.mustCommand("provider-health")
	p.expect("a message", "k1", http.StatusOK)
	p.mustCommand("outage", "sms", "60")
	p.expect("a message in the outage", "k2", http.StatusServiceUnavailable)
	p.mustCommand("outage", "all", "0")
	// What the provider refuses is no success of the command, and switches nothing on.
	if err := p.command("outage", "sms", "86401"); err == nil || !strings.Contains(err.Error(), "400") {
		t.Errorf("an outage of more than a day: %v, want the word that the provider refused it", err)
	}
	p.expect("a message after an outage that was refused", "k2b", http.StatusOK)
	p.mustCommand("throttle", "all", "60")
	p.expect("a message in the throttle", "k3", http.StatusTooManyRequests)
}

// The command brings its database when the server has none under that name, and
// an outage that was switched on outlives a restart of the process.
func TestTheProviderIsStartedTwice(t *testing.T) {
	settings := map[string]string{"PROVIDER_DATABASE_URL": missingDatabase(t)}
	first := startProvider(t, 200*time.Millisecond, settings)
	first.mustCommand("outage", "sms", "60")
	first.stop()
	first.endsWell()
	second := startProvider(t, 200*time.Millisecond, settings)
	second.expect("a message in the outage, after a restart", "k", http.StatusServiceUnavailable)
}

// The provider in compose has no address of its own set, and neither have its
// healthcheck and the commands that are run next to it. They find each other.
func TestTheProviderIsFoundWithoutASetting(t *testing.T) {
	p := startProvider(t, 200*time.Millisecond, map[string]string{"PROVIDER_ADDR": ""})
	for _, args := range [][]string{{"provider-health"}, {"outage", "sms", "60"}} {
		var discard bytes.Buffer
		if err := run(context.Background(), args, env(nil), &discard); err != nil {
			t.Errorf("scc %s next to a provider at %s: %v", strings.Join(args, " "), p.address, err)
		}
	}
}

// missingDatabase returns the address of a database that is not there yet, and
// removes it when the test ends.
func missingDatabase(t *testing.T) string {
	t.Helper()
	there := testdb.New(t)
	address, err := url.Parse(there)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(address.Path, "/") + "_provider"
	address.Path = "/" + name
	admin := testdb.Connect(t, there)
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "drop database if exists "+name+" with (force)"); err != nil {
			t.Error(err)
		}
	})
	return address.String()
}

// A connection on which no request ever comes. A server waits for such a one
// when it is asked to stop; the provider must stop all the same, and without
// calling that a failure.
func TestTheProviderStopsWithASilentConnection(t *testing.T) {
	p := startProvider(t, 200*time.Millisecond, nil)
	silent, err := net.Dial("tcp", p.address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	// The server has to have seen the connection before it is told to stop.
	p.mustCommand("provider-health")

	p.stop()
	p.endsWell()
	// Nobody answers now, and the health command says so.
	if err := p.command("provider-health"); err == nil {
		t.Error("provider-health is content with a provider that has stopped")
	}
}

// A provider that is told to stop lets the answer it is working on finish.
// The answer here is a slow one, of five and a half seconds, so that the
// stop surely comes while it is on its way: with the 20 ms of an ordinary
// answer the test saw the answer before the stop when the machine was busy.
// The stop comes as soon as the request is in the record, which the
// provider writes before it takes that time.
func TestTheProviderLetsAnAnswerFinishWhenItStops(t *testing.T) {
	p := startProvider(t, 15*time.Second, map[string]string{"PROVIDER_SLOW_RATE": "1"})
	type answer struct {
		status int
		err    error
	}
	answered := make(chan answer, 1)
	go func() {
		status, err := p.send("k1")
		answered <- answer{status, err}
	}()
	p.waitForARequest()
	select {
	case got := <-answered:
		t.Fatalf("the answer was there before the stop, so the test shows nothing: %+v", got)
	default:
	}

	p.stop()
	select {
	case got := <-answered:
		if got.err != nil || got.status != http.StatusOK {
			t.Errorf("the answer that was on its way when the provider stopped: status %d, %v; want 200", got.status, got.err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no answer")
	}
	p.endsWell()
}

// What `docker compose stop` sends is a SIGTERM. The binary has to turn it
// into the stop that the tests above make by hand, and end with 0: without
// that, the signal ends the process at once, in the middle of its answers.
func TestASIGTERMStopsTheProviderInOrder(t *testing.T) {
	if isMain() {
		return
	}
	cmd := asMain(t, "provider", "PROVIDER_DATABASE_URL="+testdb.New(t), "PROVIDER_ADDR=127.0.0.1:0", "PROVIDER_FAULTS=off")
	var out lines
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	listeningAt(t, &out, ended)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("the provider ended with %v after a SIGTERM, want exit code 0", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the provider did not end after a SIGTERM")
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
