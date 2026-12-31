package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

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
	if said := out.String(); strings.Contains(said, "one of its halves has not stopped") {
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
	if said := out.String(); strings.Contains(said, "one of its halves has not stopped") {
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
// would say to the broker now waits: the consumers wait for the answer to
// their cancelling, and the closing of each connection for an answer too.
// The worker ends all the same, twelve seconds after the stop at the
// latest, and says that it left something behind.
//
// The relay is in the middle of a write of more than the connection takes, or
// it has nothing to do. A write that waits runs into a limit of its own and
// takes the connection with it, so only the second case shows that the worker
// does not wait for the closing of the relay's connection.
func TestTheWorkerStopsAlthoughTheBrokerNoLongerAnswers(t *testing.T) {
	for what, writing := range map[string]bool{"the relay writes": true, "the relay has nothing to do": false} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			stopWithoutTheBroker(t, writing)
		})
	}
}

func stopWithoutTheBroker(t *testing.T, writing bool) {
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
	if writing {
		// Sixteen messages of a megabyte each: more than the buffers between
		// the worker and the stand-in hold, so the relay's write waits.
		if _, err := s.conn.Exec(ctx,
			`insert into outbox (delivery_id, exchange, routing_key, payload)
			 select d.id, 'notifications', 'send.sms', jsonb_build_object('pad', repeat('x', 1048576))
			 from deliveries d, generate_series(1, 16) where d.campaign_id = $1 and d.channel = 'sms'`, campaign); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second) // the relay has found the rows and is in its write
	}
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
	if said := out.String(); !strings.Contains(said, "one of its halves has not stopped") {
		t.Errorf("the worker did not say that it left its consumers behind: %s", said)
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
		"a rate that is too high":  {with("WORKER_SEND_RATE", "20000"), "at most 10000"},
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
