package delivery

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

// The outcomes of a claim.
const (
	// Stale: the message asks for an attempt that is not the row's next one,
	// or there is no such row. It is acknowledged and dropped. Missing says
	// which of the two: a message without a row is worth a line in the log.
	Stale = "stale"
	// Closed: the address can no longer be used. The row is skipped, without
	// a call, and its last_error says why: NoConsent or AddressChanged.
	Closed = "closed"
	// Wait: the channel is paused, or the row is not due. Nothing was changed.
	Wait = "wait"
	// Claimed: the row is this worker's until its lease runs out.
	Claimed = "claimed"
)

// Claim is the result of a claim.
type Claim struct {
	Outcome string
	// Missing is set for Stale when no row has the id of the message.
	Missing bool
	// Until is set for Wait: when to look again. With a paused channel and a
	// row that is not due, it is the later of the two moments.
	Until time.Time
	// Early is set for Wait when the row was not due yet. The broker is meant
	// to hold a message back until then, so this counts a setup that does not.
	Early bool
	// What a worker needs for the call, set for Claimed.
	Token      string
	LeaseUntil time.Time
	Channel    string
	Address    string
	Subject    string
	Body       string
}

var uuidForm = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Reader is a pool, a connection or a transaction.
type Reader interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Look says whether a message is stale, without a lock and without changing
// anything: it asks for an attempt that is not the row's next one, or the
// row is not waiting for an attempt, or there is no such row, and then
// missing is set too. A worker looks before it takes its turn at the rate
// limit, so that a stale message costs no turn. What Look says can be out of
// date a moment later: the claim checks again, with the row locked.
func Look(ctx context.Context, db Reader, m Message) (stale, missing bool, err error) {
	if !uuidForm.MatchString(m.DeliveryID) {
		return true, true, nil
	}
	var row candidate
	err = db.QueryRow(ctx, "select state, attempt_no from deliveries where id = $1", m.DeliveryID).Scan(&row.state, &row.attemptNo)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, true, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("look at delivery %s: %w", m.DeliveryID, err)
	}
	return !row.waitsFor(m), false, nil
}

// ClaimDelivery is the only way into the state sending. It is one short
// transaction in which nothing waits: it locks the row, checks that the
// message asks for the row's next attempt, reads consent, the pause of the
// channel and the time the row is due, and takes the row.
func ClaimDelivery(ctx context.Context, db DB, m Message, now time.Time) (Claim, error) {
	// A message whose id cannot be one is stale like one whose row is gone:
	// neither is a fault of the database, and neither may block the queue.
	if !uuidForm.MatchString(m.DeliveryID) {
		return Claim{Outcome: Stale, Missing: true}, nil
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return Claim{}, fmt.Errorf("begin the claim: %w", err)
	}
	defer rollback(ctx, tx)

	row, err := lockForClaim(ctx, tx, m.DeliveryID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Claim{Outcome: Stale, Missing: true}, nil
	case err != nil:
		return Claim{}, fmt.Errorf("read delivery %s: %w", m.DeliveryID, err)
	case !row.waitsFor(m):
		return Claim{Outcome: Stale}, nil
	}
	closed, err := row.whyClosed(ctx, tx)
	if err != nil {
		return Claim{}, err
	}
	if closed != "" {
		return row.skip(ctx, tx, closed, now)
	}
	if wait, ok := row.hasToWait(now); ok {
		return wait, nil
	}
	return row.take(ctx, tx, now)
}

// candidate is a row that a message asks for, locked.
type candidate struct {
	attempt
	state      string
	due        time.Time
	paused     *time.Time // of the channel
	customerID int64
	address    string
	subject    *string
	body       string
}

func lockForClaim(ctx context.Context, tx pgx.Tx, id string) (candidate, error) {
	row := candidate{attempt: attempt{id: id}}
	err := tx.QueryRow(ctx,
		`select d.state, d.attempts, d.attempt_no, d.next_attempt_at, d.customer_id, d.channel, d.address, d.subject, d.body,
		        (select paused_until from channel_state where channel = d.channel)
		 from deliveries d where d.id = $1 for update of d`, id).
		Scan(&row.state, &row.attempts, &row.attemptNo, &row.due, &row.customerID, &row.channel, &row.address, &row.subject, &row.body, &row.paused)
	return row, err
}

// waitsFor says whether a message asks for the row's next attempt.
func (c candidate) waitsFor(m Message) bool {
	return c.attemptNo == m.AttemptNo && (c.state == Queued || c.state == RetryWait)
}

// whyClosed says why the address of the row can no longer be used, and nothing
// when it can. Consent is read here, right before the call, and from the one
// place that defines who can be reached. The answer is in the view's own word,
// or AddressChanged when the customer no longer has this address: the row must
// not say that consent was withdrawn when nobody withdrew it.
func (c candidate) whyClosed(ctx context.Context, tx pgx.Tx) (reason string, err error) {
	err = tx.QueryRow(ctx,
		`select coalesce((select coalesce(unreachable_reason, '') from channel_reach
		                  where customer_id = $1 and channel = $2 and address = $3), $4)`,
		c.customerID, c.channel, c.address, AddressChanged).Scan(&reason)
	if err != nil {
		return "", fmt.Errorf("read the consent for delivery %s: %w", c.id, err)
	}
	return reason, nil
}

// skip ends a row without a call, so the number of calls stays what it was.
func (c candidate) skip(ctx context.Context, tx pgx.Tx, reason string, now time.Time) (Claim, error) {
	if err := c.final(ctx, tx, Skipped, c.attempts, reason, false, now); err != nil {
		return Claim{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Claim{}, fmt.Errorf("skip delivery %s: %w", c.id, err)
	}
	return Claim{Outcome: Closed}, nil
}

// hasToWait says whether the row cannot be taken yet. A message that came
// before its row is due is early, also when the channel is paused at that
// moment: a pause must not hide a broker that does not hold its messages. The
// worker looks again when both are over, the pause and the wait.
func (c candidate) hasToWait(now time.Time) (Claim, bool) {
	early := c.due.After(now)
	paused := c.paused != nil && c.paused.After(now)
	if !early && !paused {
		return Claim{}, false
	}
	until := c.due
	if paused && c.paused.After(until) {
		until = *c.paused
	}
	return Claim{Outcome: Wait, Until: until, Early: early}, true
}

// take gives the row to the worker until its lease runs out.
func (c candidate) take(ctx context.Context, tx pgx.Tx, now time.Time) (Claim, error) {
	claim := Claim{Outcome: Claimed, Channel: c.channel, Address: c.address, Body: c.body}
	// A moment on the wall clock, like the one in the row, which a sweeper
	// compares with its own clock. A time of Go also carries a reading of
	// a clock that stands still while the machine sleeps, and a comparison
	// would use that one: Round(0) takes it away.
	claim.LeaseUntil = now.Add(Lease).Round(0)
	if c.subject != nil {
		claim.Subject = *c.subject
	}
	err := tx.QueryRow(ctx,
		`update deliveries set state = 'sending', lease_token = gen_random_uuid(), lease_until = $2, last_attempt_at = $3
		 where id = $1 returning lease_token::text`, c.id, claim.LeaseUntil, now).Scan(&claim.Token)
	if err != nil {
		return Claim{}, fmt.Errorf("claim delivery %s: %w", c.id, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Claim{}, fmt.Errorf("claim delivery %s: %w", c.id, err)
	}
	return claim, nil
}
