// Package system tests the binary as it is deployed: every part in a process
// of its own, which can be killed. What one part does is tested where it is
// written; here is what only shows with several of them, and with time.
package system

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// binary is the program, built once for all tests of this package.
var binary string

func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("", "scc")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binary = filepath.Join(folder, "scc")
	build := exec.Command("go", "build", "-o", binary, "../../cmd/scc")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if said, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build the binary: %v\n%s", err, said)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.Remove(binary)
	_ = os.Remove(folder)
	os.Exit(code)
}

// process is one running part.
type process struct {
	t    *testing.T
	name string
	cmd  *exec.Cmd
	mu   sync.Mutex
	said bytes.Buffer
	done chan struct{}
}

func (p *process) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.said.Write(b)
}

func (p *process) output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.said.String()
}

// kill ends a process as a crash does: at once, and without a word to it.
func (p *process) kill() {
	p.t.Helper()
	if err := p.cmd.Process.Kill(); err != nil {
		p.t.Errorf("kill %s: %v", p.name, err)
	}
	<-p.done
}

// address waits until a process says where it listens.
func (p *process) address() string {
	p.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, rest, found := strings.Cut(p.output(), ": listening on "); found {
			if at, _, whole := strings.Cut(rest, "\n"); whole {
				return "http://" + at
			}
		}
		select {
		case <-p.done:
			p.t.Fatalf("%s ended before it listened: %s", p.name, p.output())
		default:
		}
	}
	p.t.Fatalf("%s did not say where it listens: %s", p.name, p.output())
	return ""
}

// stage is what the parts share: the databases, a virtual host of the
// broker, and a provider that runs.
type stage struct {
	t           *testing.T
	app, record *pgx.Conn
	env         map[string]string
	campaign    int64
	perChannel  int
}

// start prepares a campaign with as many messages for each channel, and the
// provider, without injected faults.
func start(t *testing.T, perChannel int) *stage {
	t.Helper()
	ctx := context.Background()
	appURL, recordURL := testdb.New(t), testdb.New(t)
	s := &stage{t: t, app: testdb.Connect(t, appURL), record: testdb.Connect(t, recordURL), perChannel: perChannel}
	s.env = map[string]string{
		"DATABASE_URL": appURL, "AMQP_URL": testbroker.New(t), "WORKER_ADDR": "127.0.0.1:0",
		"PROVIDER_DATABASE_URL": recordURL, "PROVIDER_RECORD_URL": recordURL, "PROVIDER_ADDR": "127.0.0.1:0",
		// No fault that a test did not ask for. The answers take their time,
		// 20 to 150 ms, so that calls are on their way at any moment.
		"PROVIDER_RETRYABLE_RATE": "0", "PROVIDER_PERMANENT_RATE": "0", "PROVIDER_THROTTLE_RATE": "0", "PROVIDER_LOST_RATE": "0", "PROVIDER_SLOW_RATE": "0",
	}
	if err := store.Migrate(ctx, s.app); err != nil {
		t.Fatal(err)
	}
	s.env["PROVIDER_URL"] = s.run("provider").address()

	s.exec(`insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email)
	        select g, 'Test', '1990-01-01', 'tr', 'standard', (905300000000 + g)::text, g || '@example.com' from generate_series(1, $1) g`, perChannel)
	s.exec("insert into channel_consents (channel, address, allowed) select 'sms', phone, true from customers union all select 'email', email, true from customers")
	return s
}

func (s *stage) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.app.Exec(context.Background(), sql, args...); err != nil {
		s.t.Fatalf("%s: %v", sql, err)
	}
}

// approve writes the rows of the campaign and their messages, as an approval does.
func (s *stage) approve() {
	s.t.Helper()
	ctx := context.Background()
	tx, err := s.app.Begin(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.QueryRow(ctx, "insert into campaigns (brief) values ('b') returning id").Scan(&s.campaign); err != nil {
		s.t.Fatal(err)
	}
	recipients := make([]delivery.Recipient, 0, 2*s.perChannel)
	for i := 1; i <= s.perChannel; i++ {
		recipients = append(recipients,
			delivery.Recipient{CustomerID: int64(i), Channel: broker.SMS, Address: strconv.Itoa(905300000000 + i), Body: "Merhaba"},
			delivery.Recipient{CustomerID: int64(i), Channel: broker.Email, Address: strconv.Itoa(i) + "@example.com", Subject: "Konu", Body: "Merhaba"})
	}
	if err := delivery.Enqueue(ctx, tx, s.campaign, recipients, time.Now()); err != nil {
		s.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		s.t.Fatal(err)
	}
}

// run starts a part. It is killed when the test ends.
func (s *stage) run(args ...string) *process {
	s.t.Helper()
	p := &process{t: s.t, name: strings.Join(args, " "), cmd: exec.Command(binary, args...), done: make(chan struct{})} //nolint:gosec // the binary of this test
	p.cmd.Env = os.Environ()
	for name, value := range s.env {
		p.cmd.Env = append(p.cmd.Env, name+"="+value)
	}
	p.cmd.Stdout, p.cmd.Stderr = p, p
	if err := p.cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	go func() {
		_ = p.cmd.Wait()
		close(p.done)
	}()
	s.t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.done
		if s.t.Failed() {
			s.t.Logf("%s said:\n%s", p.name, p.output())
		}
	})
	return p
}

// command runs a command to its end.
func (s *stage) command(args ...string) (string, error) {
	p := s.run(args...)
	<-p.done
	if code := p.cmd.ProcessState.ExitCode(); code != 0 {
		return p.output(), fmt.Errorf("exit status %d", code)
	}
	return p.output(), nil
}

func (s *stage) count(sql string, args ...any) (n int) {
	s.t.Helper()
	if err := s.app.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		s.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (s *stage) until(what string, within time.Duration, holds func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if holds() {
			return
		}
	}
	s.t.Fatalf("after %v it is not so: %s", within, what)
}

func (s *stage) completed() bool {
	return s.count("select count(*) from campaigns where status = 'completed'") == 1
}

// answers returns how many answers of the provider a worker has counted.
func answers(t *testing.T, at string) (n int) {
	t.Helper()
	response, err := http.Get(at + "/metrics") //nolint:gosec,noctx // a worker of this test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "scc_provider_answers_total{") {
			value, err := strconv.Atoi(line[strings.LastIndex(line, " ")+1:])
			if err != nil {
				t.Fatal(err)
			}
			n += value
		}
	}
	return n
}

// busiest returns the most requests that reached the provider on a channel in
// any window of a length.
func (s *stage) busiest(channel, window string) int {
	return s.fromRecord(`select coalesce(max(n), 0) from (select count(*) over (order by arrived_at range between $2::interval - interval '1 microsecond' preceding and current row) as n
	                     from requests where channel = $1) w`, channel, window)
}

// fromRecord asks the record of the provider for a number.
func (s *stage) fromRecord(sql string, args ...any) (n int) {
	s.t.Helper()
	if err := s.record.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		s.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// right says what has to hold after every campaign, whatever happened on the
// way: all is sent, nobody got two, the limit was kept, and the comparison
// with the record of the provider agrees.
func (s *stage) right() {
	s.t.Helper()
	if n := s.count("select count(*) from deliveries where state = 'sent'"); n != 2*s.perChannel {
		s.t.Errorf("%d messages are sent, want %d", n, 2*s.perChannel)
	}
	if all, addresses := s.fromRecord("select count(*) from requests where result = 'accepted'"), s.fromRecord("select count(distinct (channel, address)) from requests where result = 'accepted'"); all != 2*s.perChannel || addresses != all {
		s.t.Errorf("the provider accepted %d messages for %d addresses, want %d for as many", all, addresses, 2*s.perChannel)
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		if n := s.busiest(channel, "1 second"); n > 100 {
			s.t.Errorf("%d requests of %s reached the provider in one second, and it takes 100", n, channel)
		}
	}
	if n := s.count("select count(*) from outbox where exchange = $1", broker.DeadLetterExchange); n != 0 {
		s.t.Errorf("%d messages went to a dead letter queue", n)
	}
	if said, err := s.command("reconcile", strconv.FormatInt(s.campaign, 10)); err != nil {
		s.t.Errorf("reconcile: %v\n%s", err, said)
	}
}

// Two workers and one campaign. One of them reads each queue, so that both
// together keep to the limit of the provider. The one that sends is killed
// in the middle, with calls on their way. The other takes over, and when the
// leases of the killed one are over it asks the provider again under the same
// keys: nobody is left out, and nobody gets two.
func TestTwoWorkersOneOfWhichIsKilled(t *testing.T) {
	t.Parallel()
	s := start(t, 750)
	workers := []*process{s.run("worker"), s.run("worker")}
	addresses := []string{workers[0].address(), workers[1].address()}
	s.approve()
	began := time.Now()
	s.until("a third is sent", 30*time.Second, func() bool { return s.count("select count(*) from deliveries where state = 'sent'") >= 500 })

	// The rate of the plan: more than 55 first calls a second, and with the
	// other worker standing by.
	for _, channel := range []string{broker.SMS, broker.Email} {
		if n := s.busiest(channel, "3 seconds"); n < 3*55 {
			t.Errorf("%d requests of %s in the best three seconds, want more than 55 a second", n, channel)
		}
	}
	active := 0
	if answers(t, addresses[1]) > answers(t, addresses[0]) {
		active = 1
	}
	workers[active].kill()
	killed := time.Now()
	// PostgreSQL ends what it had been sent before, and then the rows of the
	// killed worker are those that were claimed before that moment.
	time.Sleep(2 * time.Second)
	claimed := s.count("select count(*) from deliveries where state = 'sending' and last_attempt_at < $1", killed)
	s.until("the campaign is completed", 90*time.Second, s.completed)
	t.Logf("%d rows were claimed by the worker that was killed; the campaign took %v", claimed, time.Since(began).Round(time.Second))
	if claimed == 0 {
		t.Error("no call was on its way when the worker was killed, so this shows nothing")
	}
	if n := s.count("select count(*) from deliveries where maybe_delivered"); n < claimed {
		t.Errorf("%d rows are marked as maybe delivered, want at least the %d whose worker was killed", n, claimed)
	}
	if took := time.Since(began); took > 75*time.Second {
		t.Errorf("the campaign took %v", took)
	}
	s.right()
}

// The provider is closed for one channel, long enough for its retry queue to
// fill. The other channel goes on as if nothing had happened. Afterwards both
// queues of the first one are full, and together they keep to the limit.
func TestAnOutageOfOneChannel(t *testing.T) {
	t.Parallel()
	s := start(t, 500)
	if said, err := s.command("outage", "sms", "6"); err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	s.run("worker")
	s.run("worker")
	s.approve()
	s.until("every e-mail is sent", 30*time.Second, func() bool {
		return s.count("select count(*) from deliveries where channel = 'email' and state = 'sent'") == 500
	})
	if n := s.count("select count(*) from deliveries where channel = 'sms' and attempts > 0 and state <> 'sent'"); n == 0 {
		t.Error("no SMS waits for a repeat when the e-mails are done, so this shows nothing")
	}
	s.until("the campaign is completed", 90*time.Second, s.completed)
	if n := s.count("select count(*) from deliveries where channel = 'email' and attempts > 1"); n != 0 {
		t.Errorf("%d e-mails were tried again, and their channel was open", n)
	}
	// Both queues of the channel sent at the same time: more than one alone may.
	if n := s.busiest("sms", "3 seconds"); n <= 3*70 {
		t.Errorf("%d SMS in the best three seconds, so the two queues never sent together", n)
	}
	s.right()
}

// gate passes connections on to an address, and can be closed: then every
// connection breaks, and a new one is taken and dropped at once, as while
// a server starts again.
type gate struct {
	mu     sync.Mutex
	closed bool
	open   map[net.Conn]bool
}

func (g *gate) set(closed bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = closed
	for c := range g.open {
		if closed {
			_ = c.Close()
			delete(g.open, c)
		}
	}
}

func (g *gate) keep(c net.Conn) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		_ = c.Close()
		return false
	}
	g.open[c] = true
	return true
}

// through returns the address of a server as it is reached through a gate.
func through(t *testing.T, address string) (string, *gate) {
	t.Helper()
	at, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	server := at.Host
	listener, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // closed when the test ends
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	g := &gate{open: map[net.Conn]bool{}}
	go func() {
		for {
			outside, err := listener.Accept()
			if err != nil {
				return
			}
			if !g.keep(outside) {
				continue
			}
			go func() {
				defer func() { _ = outside.Close() }()
				inside, err := net.Dial("tcp", server) //nolint:noctx // closed with the other side
				if err != nil || !g.keep(inside) {
					return
				}
				go func() {
					_, _ = io.Copy(inside, outside)
					_ = inside.Close()
				}()
				_, _ = io.Copy(outside, inside)
			}()
		}
	}()
	at.Host = listener.Addr().String()
	return at.String(), g
}

// PostgreSQL is gone for a while in the middle of a campaign. The workers
// keep their messages, no message goes to a dead letter queue, and the
// campaign ends when the database is back.
func TestTheDatabaseIsGoneForAWhile(t *testing.T) {
	t.Parallel()
	s := start(t, 400)
	address, database := through(t, s.env["DATABASE_URL"])
	direct := s.env["DATABASE_URL"]
	s.env["DATABASE_URL"] = address
	s.run("worker").address()
	s.run("worker").address()
	s.approve()
	s.until("a quarter is sent", 30*time.Second, func() bool { return s.count("select count(*) from deliveries where state = 'sent'") >= 200 })
	database.set(true)
	time.Sleep(time.Second) // what was on its way has ended
	before := s.count("select count(*) from deliveries where state = 'sent'")
	time.Sleep(6 * time.Second)
	if n := s.count("select count(*) from deliveries where state = 'sent'"); n != before {
		t.Errorf("%d messages became sent without a database", n-before)
	}
	database.set(false)
	s.until("the campaign is completed", 90*time.Second, s.completed)
	s.env["DATABASE_URL"] = direct
	s.right()
}
