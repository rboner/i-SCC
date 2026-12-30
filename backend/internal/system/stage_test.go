package system

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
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
