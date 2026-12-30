package delivery

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// watchedDB hands out transactions that note with what context they are
// rolled back. before, when set, runs right before each rollback.
type watchedDB struct {
	DB
	seen   *rolledBack
	before func()
}

type rolledBack struct {
	called  bool
	limited bool  // the context had a deadline
	over    error // what the context said when the rollback began
}

func (d watchedDB) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := d.DB.Begin(ctx)
	return watchedTx{tx, d}, err
}

type watchedTx struct {
	pgx.Tx
	db watchedDB
}

func (x watchedTx) Rollback(ctx context.Context) error {
	if x.db.before != nil {
		x.db.before()
	}
	_, limited := ctx.Deadline()
	*x.db.seen = rolledBack{called: true, limited: limited, over: ctx.Err()}
	return x.Tx.Rollback(ctx)
}

// The clean-up of a step does not end with the caller's context, and must
// not be without any limit either: a database that has stopped answering
// would hold the worker there.
func TestTheRollbackHasATimeLimitOfItsOwn(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	var seen rolledBack
	// No limit on the caller's side, and a stale message, so that the step
	// ends in its rollback.
	if _, err := ClaimDelivery(context.Background(), watchedDB{DB: conn, seen: &seen}, Message{DeliveryID: id, AttemptNo: 2}, t0); err != nil {
		t.Fatal(err)
	}
	if !seen.called || !seen.limited {
		t.Errorf("the rollback: %+v, want one with a time limit", seen)
	}
}

// A worker that is shutting down gives up in the middle of a step. The
// rollback still has to reach the database: with a context that is over,
// pgx does not roll back, it closes the connection.
func TestTheRollbackRunsWhenTheCallerHasGivenUp(t *testing.T) {
	conn, campaign := open(t)
	id := enqueue(t, conn, campaign, toPhone)[0]
	ctx, giveUp := context.WithCancel(context.Background())
	defer giveUp()
	var seen rolledBack
	// The caller gives up after the row was read, right before the clean-up.
	db := watchedDB{DB: conn, seen: &seen, before: giveUp}
	if _, err := ClaimDelivery(ctx, db, Message{DeliveryID: id, AttemptNo: 2}, t0); err != nil {
		t.Fatal(err)
	}
	if !seen.called || seen.over != nil {
		t.Errorf("the rollback: %+v, want one with a context that is not over", seen)
	}
	if ctx.Err() == nil {
		t.Fatal("the caller's context was not ended, so the test showed nothing")
	}
	// The connection is still there, and the lock of the row is gone.
	if c := claim(t, conn, id, 1, t0); c.Outcome != Claimed {
		t.Errorf("a claim on the same connection afterwards: %+v", c)
	}
}
