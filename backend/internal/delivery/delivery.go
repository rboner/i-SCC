// Package delivery holds the states of a message and the steps that move a
// row of the table deliveries from one state to the next. Each step is one
// transaction in PostgreSQL, which holds the state and decides. A message in
// the broker is only a request to make one attempt.
//
// docs/delivery-states.md has the table of the transitions this package
// implements, and the rules that hold in every state.
//
// message.go has what travels through the broker, enqueue.go the approval,
// claim.go the way into sending and result.go the way out of it, sweep.go what
// is done for workers and campaigns that nobody tends.
package delivery

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The states of a delivery. The first three are open, the last four final.
const (
	Queued    = "queued"
	Sending   = "sending"
	RetryWait = "retry_wait"
	Sent      = "sent"
	Failed    = "failed"
	Dead      = "dead"
	Skipped   = "skipped"
)

// Why a row was skipped at its claim, as its last_error has it.
const (
	// NoConsent is the word of the view channel_reach for an address whose
	// consent is gone.
	NoConsent = "no_consent"
	// AddressChanged: the address of the row is not the customer's address
	// for the channel any more. The view has no row for it then.
	AddressChanged = "address_changed"
)

const (
	// MaxCalls is how many calls a row gets before somebody takes it out of
	// the dead letter queue: the first call and five repeats.
	MaxCalls = 6
	// Lease is how long a worker owns a row it has claimed.
	Lease = 20 * time.Second
)

// DB is a connection, a pool, or a transaction that is open on one.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Execer runs one statement: a connection, a pool or a transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// rollback undoes a transaction that was not committed. After a commit it
// does nothing. It does not end with the caller's context, which may be over
// by now, and it has a time limit of its own, so that a database that has
// stopped answering cannot hold a worker here for ever.
func rollback(ctx context.Context, tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}

// text returns an error text as PostgreSQL can store it: an answer of the
// provider that was cut in the middle of a letter, or holds a NUL, must not
// keep the result of its call from being written.
func text(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "?")
}
