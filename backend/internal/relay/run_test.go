package relay_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/relay"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// The relay publishes what is written while it runs, goes on after the
// database failed and says so in its log, and ends without an error when it
// is told to stop.
func TestTheRelayRunsUntilItIsStopped(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	db := &flaky{DB: testdb.Connect(t, b.url)}
	db.failures.Store(1)
	var log recorder
	done := b.runOn(ctx, b.relay, db, short, log.logger())

	sms, _ := b.approve()
	queue := b.consume(broker.SendQueue(broker.SMS))
	if _, m := b.next(queue, 5*time.Second); m.DeliveryID != sms {
		t.Errorf("the message asks for %+v", m)
	}
	if said := log.String(); strings.Count(said, "the relay will try again") != 1 || !strings.Contains(said, "the database does not answer") {
		t.Errorf("the log after one failure of the database: %q", said)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v, want no error after a stop", err)
	}
}

// flaky is a database whose first transactions cannot be opened.
type flaky struct {
	relay.DB
	failures atomic.Int32
}

func (f *flaky) Begin(ctx context.Context) (pgx.Tx, error) {
	if f.failures.Add(-1) >= 0 {
		return nil, errors.New("the database does not answer")
	}
	return f.DB.Begin(ctx)
}

// A round publishes its rows and then cannot mark them. The next round
// publishes them again and marks them. The relay says that it tried again;
// it does not say that the broker refused something, because it did not.
func TestARoundThatFailedIsNotCountedAsRefused(t *testing.T) {
	b := start(t, 2, relay.ConfirmWait)
	b.approve() // two rows: a whole batch
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var log recorder
	done := b.runOn(ctx, b.relay, failingMark{testdb.Connect(t, b.url), &atomic.Bool{}}, short, log.logger())
	eventually(t, 10*time.Second, "both rows are marked", func() bool { return len(b.unpublished()) == 0 })
	time.Sleep(300 * time.Millisecond) // some rounds more, with nothing to do
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
	said := log.String()
	if strings.Count(said, "the relay will try again") != 1 {
		t.Errorf("the log does not have the one round that failed: %q", said)
	}
	if strings.Contains(said, "the broker did not take every message") {
		t.Errorf("the relay says that the broker refused something, and it took everything: %q", said)
	}
}

// timed is a database that notes when each round begins, and whose first
// rounds do what a test says: fail at once, or hang until the round gives up.
type timed struct {
	relay.DB
	mu     sync.Mutex
	began  []time.Time
	fail   int       // so many of the first rounds fail
	hang   int       // so many of the first rounds hang
	gaveUp time.Time // when the last round that hung was given up
}

func (d *timed) Begin(ctx context.Context) (pgx.Tx, error) {
	d.mu.Lock()
	d.began = append(d.began, time.Now())
	n := len(d.began)
	d.mu.Unlock()
	switch {
	case n <= d.hang:
		<-ctx.Done()
		d.mu.Lock()
		d.gaveUp = time.Now()
		d.mu.Unlock()
		return nil, ctx.Err()
	case n <= d.fail:
		return nil, errors.New("the database does not answer")
	}
	return d.DB.Begin(ctx)
}

func (d *timed) rounds() []time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]time.Time(nil), d.began...)
}

// After a round that failed the relay waits a second before the next one,
// whatever its idle time is: a database in trouble is not asked five times
// a second, and the log does not fill with the same line.
func TestAFailedRoundIsFollowedByAPause(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	b.approve()
	db := &timed{DB: testdb.Connect(t, b.url), fail: 2}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := b.runOn(ctx, b.relay, db, short, quiet)
	eventually(t, 10*time.Second, "the rows are published after two rounds that failed", func() bool { return len(b.unpublished()) == 0 })
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
	began := db.rounds()
	for i := 1; i <= 2; i++ {
		if gap := began[i].Sub(began[i-1]); gap < time.Second || gap > 3*time.Second {
			t.Errorf("round %d began %v after the failed round before it, want a second", i+1, gap)
		}
	}
}

// A database that keeps its connection and does not answer: the round is
// given up after three times the wait for its confirmations, the relay says
// so, and the next round goes through.
func TestARoundHasATimeLimit(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	r := b.newRelay(relay.Batch, 200*time.Millisecond)
	db := &timed{DB: testdb.Connect(t, b.url), hang: 1}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var log recorder
	// The first round begins at once. Its clock runs before it asks the
	// database, so from there on it would look a little shorter than it is.
	begun := time.Now()
	done := b.runOn(ctx, r, db, short, log.logger())
	if _, m := b.next(b.consume(broker.SendQueue(broker.SMS)), 10*time.Second); m.DeliveryID != sms {
		t.Errorf("the message asks for %+v", m)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
	db.mu.Lock()
	waited := db.gaveUp.Sub(begun)
	db.mu.Unlock()
	if waited < 600*time.Millisecond || waited > 3*time.Second {
		t.Errorf("the round that hung was given up after %v, want three times its wait of 200 ms", waited)
	}
	if said := log.String(); strings.Count(said, "the relay will try again") != 1 {
		t.Errorf("the log does not have the one round that was given up: %q", said)
	}
}

// stuck is a database that fails in the middle of a round and then does not
// answer the rollback either.
type stuck struct{ relay.DB }

func (d stuck) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := d.DB.Begin(ctx)
	return stuckTx{tx}, err
}

type stuckTx struct{ pgx.Tx }

func (stuckTx) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("the database does not answer")
}

func (tx stuckTx) Rollback(ctx context.Context) error {
	<-ctx.Done()
	return tx.Tx.Rollback(context.Background())
}

// The rollback does not end with the context of the round, which may be over by
// then. It has five seconds of its own, so that a stop of the relay ends.
func TestARollbackHasATimeLimit(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	db := stuck{testdb.Connect(t, b.url)}
	ended := make(chan error, 1)
	go func() {
		_, err := b.relay.Once(context.Background(), db)
		ended <- err
	}()
	select {
	case err := <-ended:
		if err == nil {
			t.Error("a round without its rows ended without an error")
		}
	case <-time.After(10 * time.Second):
		t.Error("the round still waits for its rollback after ten seconds")
	}
}

// After a round that took a whole batch, the next one follows at once: with a
// pause after every round a backlog would go out one batch at a time.
func TestAFullRoundIsFollowedAtOnce(t *testing.T) {
	b := start(t, 1, relay.ConfirmWait)
	_, email := b.approve() // two rows, the e-mail second
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := b.run(ctx, b.relay, time.Minute, quiet)
	if _, m := b.next(b.consume(broker.SendQueue(broker.Email)), 5*time.Second); m.DeliveryID != email {
		t.Errorf("the message asks for %+v", m)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
}

// The database ends the relay's connections, as a restart of PostgreSQL does.
// The relay goes on with new ones.
func TestTheRelayGoesOnAfterItLostItsConnections(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := b.run(ctx, b.relay, short, quiet)
	time.Sleep(100 * time.Millisecond) // some rounds, so that the pool has a connection to lose
	b.exec("select pg_terminate_backend(pid) from pg_stat_activity where datname = current_database() and pid <> pg_backend_pid()")
	sms, _ := b.approve()
	if _, m := b.next(b.consume(broker.SendQueue(broker.SMS)), 5*time.Second); m.DeliveryID != sms {
		t.Errorf("the message asks for %+v", m)
	}
	stop()
	if err := ended(t, done, 5*time.Second); err != nil {
		t.Errorf("the relay ended with %v", err)
	}
}

// Without its connection the relay cannot publish, and it must not look
// alive: it ends with an error, also when the outbox is empty.
func TestTheRelayEndsWhenItsConnectionIsClosed(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	conn := testbroker.Dial(t, b.vhost)
	r, err := relay.New(conn, relay.Batch, relay.ConfirmWait)
	if err != nil {
		t.Fatal(err)
	}
	done := b.run(context.Background(), r, short, quiet)
	time.Sleep(100 * time.Millisecond) // some rounds with nothing to do
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ended(t, done, 5*time.Second); err == nil || !strings.Contains(err.Error(), "the AMQP channel of the relay is closed") {
		t.Errorf("the relay ended with %v, want the error of a closed channel", err)
	}
}

// A row that names an exchange that does not exist is not returned: the
// broker closes the channel for it. The relay ends, and its error has the
// broker's reason.
func TestAnExchangeThatDoesNotExistEndsTheRelay(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.once(b.relay)
	b.exec("insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, 'nowhere', 'send.sms', '{}')", sms)
	done := b.run(context.Background(), b.relay, short, quiet)
	err := ended(t, done, 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "nowhere") || !strings.Contains(err.Error(), "404") {
		t.Errorf("the relay ended with %v, want the broker's 404 for the exchange", err)
	}
	if left := b.unpublished(); len(left) != 1 {
		t.Errorf("rows %v are unpublished, want the one for the missing exchange", left)
	}
}

// A message without a queue ends the relay: the topology is broken, and the
// process that runs it has to stop and say so.
func TestTheRelayEndsWhenAMessageComesBack(t *testing.T) {
	b := start(t, relay.Batch, relay.ConfirmWait)
	sms, _ := b.approve()
	b.exec("insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, $2, 'send.fax', '{}')", sms, broker.Exchange)
	done := b.run(context.Background(), b.relay, short, quiet)
	if err := ended(t, done, 5*time.Second); !errors.Is(err, relay.ErrUnroutable) {
		t.Errorf("the relay ended with %v, want the error of a message without a queue", err)
	}
}
