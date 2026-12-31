package worker

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
)

// shaky is a database that fails when a test says so: a look, the opening of
// a transaction and a statement of its own, each by its number. A
// transaction can also hang, until its caller gives up, or commit and lose the
// answer. onFail runs at every failure.
type shaky struct {
	DB
	looks, begins, execs       atomic.Int32
	failLook, failTx, failExec map[int32]bool
	hangLook, hangTx, loseTx   map[int32]bool
	failures                   atomic.Int32
	onFail                     func()
}

var errShaky = errors.New("the database does not answer")

func (s *shaky) fail() error {
	s.failures.Add(1)
	if s.onFail != nil {
		s.onFail()
	}
	return errShaky
}

type failedRow struct{ err error }

func (r failedRow) Scan(...any) error { return r.err }

func (s *shaky) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	n := s.looks.Add(1)
	if s.hangLook[n] {
		<-ctx.Done()
		return failedRow{ctx.Err()}
	}
	if s.failLook[n] {
		return failedRow{s.fail()}
	}
	return s.DB.QueryRow(ctx, sql, args...)
}

func (s *shaky) Begin(ctx context.Context) (pgx.Tx, error) {
	n := s.begins.Add(1)
	if s.hangTx[n] {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if s.failTx[n] {
		return nil, s.fail()
	}
	tx, err := s.DB.Begin(ctx)
	if err == nil && s.loseTx[n] {
		return lostTx{tx, s}, nil
	}
	return tx, err
}

// lostTx commits, and its caller gets an error.
type lostTx struct {
	pgx.Tx
	db *shaky
}

func (l lostTx) Commit(ctx context.Context) error {
	if err := l.Tx.Commit(ctx); err != nil {
		return err
	}
	return l.db.fail()
}

func (s *shaky) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if s.failExec[s.execs.Add(1)] {
		return pgconn.CommandTag{}, s.fail()
	}
	return s.DB.Exec(ctx, sql, args...)
}

// The database fails at the look, at the claim and at the writing of the
// result. The message is kept through all of it and acknowledged at the end,
// and the provider is called once: a result that cannot be written is
// written later, the call is not made again.
func TestAFailureOfTheDatabaseIsWaitedOut(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	// One message only, so that the numbers below are its steps: the e-mail
	// of the approval never gets into its queue.
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &shaky{DB: b.db,
		failLook: map[int32]bool{1: true},          // the first look
		failTx:   map[int32]bool{1: true, 3: true}, // the first claim, and the first try to write the result
	}
	w := b.run(quick(), db)
	if r := b.until(sms, delivery.Sent); r.attempts != 1 {
		t.Errorf("the row is %+v", r)
	}
	// After each failure the worker waits before it tries again: a database
	// that is in trouble is not asked a thousand times a second.
	if took := time.Since(w.started); took < 3*quick().Pause {
		t.Errorf("three failures of the database were over after %v, with a pause of %v after each", took, quick().Pause)
	}
	if n := db.failures.Load(); n != 3 {
		t.Fatalf("the database failed %d times, want 3: the test did not reach every step", n)
	}
	if calls := b.provider.got(sms); len(calls) != 1 {
		t.Errorf("the provider got %d calls, want 1", len(calls))
	}
	said := b.log.String()
	for _, what := range []string{"look at the row will be tried again", "claim the row will be tried again", "write the result will be tried again"} {
		if !strings.Contains(said, what) {
			t.Errorf("the log does not say %q: %q", what, said)
		}
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message is back in its queue: it was not acknowledged")
	}
}

// The same for the look at a row, the first question a message asks: it has
// its time too, and is asked again.
func TestALookThatHangsIsTriedAgain(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &shaky{DB: b.db, hangLook: map[int32]bool{1: true}}
	cfg := quick()
	cfg.Write = time.Second
	w := b.run(cfg, db)
	if r := b.until(sms, delivery.Sent); r.attempts != 1 {
		t.Errorf("the row is %+v", r)
	}
	if took := time.Since(w.started); took < time.Second {
		t.Errorf("the row was sent after %v, before the look that hung had its second", took)
	}
	if said := b.log.String(); !strings.Contains(said, "look at the row will be tried again") {
		t.Errorf("the log: %q", said)
	}
}

// The same for the claim, the first transaction of a message. A stop does not
// end a claim that has begun, so its own time is the only limit it has.
func TestAClaimThatHangsIsTriedAgain(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &shaky{DB: b.db, hangTx: map[int32]bool{1: true}}
	cfg := quick()
	cfg.Write = time.Second
	w := b.run(cfg, db)
	if r := b.until(sms, delivery.Sent); r.attempts != 1 {
		t.Errorf("the row is %+v", r)
	}
	if took := time.Since(w.started); took < time.Second {
		t.Errorf("the row was sent after %v, before the claim that hung had its second", took)
	}
	if n := b.provider.count(); n != 1 {
		t.Errorf("the provider got %d calls, want 1", n)
	}
	if said := b.log.String(); !strings.Contains(said, "claim the row will be tried again") {
		t.Errorf("the log: %q", said)
	}
}

// A write that hangs, on a database that does not answer or on a row that
// somebody else holds, is given up after its time and tried again. Without a
// limit the handler would wait there for ever, with its connection.
func TestAWriteThatHangsIsTriedAgain(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &shaky{DB: b.db, hangTx: map[int32]bool{2: true}} // the claim is the first transaction, the result the second
	cfg := quick()
	// A second, and not less: on a busy machine an ordinary claim can take a
	// few hundred milliseconds, and a claim that runs into its limit while it
	// commits leaves a row that is claimed and gets no call.
	cfg.Write = time.Second
	w := b.run(cfg, db)
	if r := b.until(sms, delivery.Sent); r.attempts != 1 {
		t.Errorf("the row is %+v", r)
	}
	if took := time.Since(w.started); took < time.Second {
		t.Errorf("the row was sent after %v, before the write that hung had its second", took)
	}
	if n := b.provider.count(); n != 1 {
		t.Errorf("the provider got %d calls, want 1", n)
	}
	if said := b.log.String(); !strings.Contains(said, "write the result will be tried again") {
		t.Errorf("the log: %q", said)
	}
}

// The result of a call is written, and only the answer of the database is
// lost. The next try finds the row no longer claimed. The log says that the
// earlier try may have written the result, and not that the lease was lost:
// nobody else has touched the row. The call is not made again.
func TestAResultThatIsWrittenWithoutAnAnswer(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &shaky{DB: b.db, loseTx: map[int32]bool{2: true}} // the claim is the first transaction, the result the second
	w := b.run(quick(), db)
	eventually(t, 5*time.Second, "the worker says that the row is no longer claimed", func() bool {
		return strings.Contains(b.log.String(), "the row is no longer claimed: an earlier try has written the result")
	})
	if said := b.log.String(); strings.Contains(said, "the lease was lost before the result was written") {
		t.Errorf("the log speaks of a lost lease, and the result is written: %q", said)
	}
	if err := w.stop(); err != nil {
		t.Error(err)
	}
	if r := b.row(sms); r.state != delivery.Sent || r.attempts != 1 {
		t.Errorf("the row is %+v, want what the first try wrote", r)
	}
	if n := b.provider.count(); n != 1 {
		t.Errorf("the provider got %d calls, want 1", n)
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message is back in its queue: it was not acknowledged")
	}
}
