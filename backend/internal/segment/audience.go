package segment

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ReaderRole is the database role the audience query runs as. A migration
// creates it and lets it read the customers and their events. It is never
// given a right to write.
const ReaderRole = "scc_audience_reader"

// Beginner is a connection, or a transaction that is open on one.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Audience returns the ids of the customers of a segment as they were at
// asOf, lowest first.
//
// The text of the query is fixed and its values are arguments, so a rule
// cannot change it. The role is a second net behind that: the query runs
// after every right but reading two tables was given up, and the role is
// given back right after the query, before anything else happens.
//
// On a connection the query gets a transaction of its own. Inside a
// transaction of the caller it gets a savepoint. Either is undone when the
// query has been read, and the change of role with it, so the caller goes
// on with the role it had, also when that was one it had set for itself.
func Audience(ctx context.Context, conn Beginner, s Segment, asOf time.Time) (ids []int64, err error) {
	query, err := Compile(s, asOf)
	if err != nil {
		return nil, err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin the audience query: %w", err)
	}
	// For the ways out that fail. After the rollback below it does nothing.
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	// The name is a constant of this package, not a value from anywhere.
	if _, err := tx.Exec(ctx, "set local role "+ReaderRole); err != nil {
		return nil, fmt.Errorf("become the read-only role: %w", err)
	}
	rows, err := tx.Query(ctx, query.SQL, query.Args...)
	if err != nil {
		return nil, fmt.Errorf("select the audience: %w", err)
	}
	ids, err = pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("read the audience: %w", err)
	}
	// The query only read, so nothing is lost by undoing it. "reset role"
	// would go back to the role of the connection, not to the one before.
	if err := tx.Rollback(ctx); err != nil {
		return nil, fmt.Errorf("give the read-only role back: %w", err)
	}
	return ids, nil
}
