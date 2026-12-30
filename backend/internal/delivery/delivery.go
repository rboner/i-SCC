// Package delivery holds the states of a message and the steps that move a
// row of the table deliveries from one state to the next. Each step is one
// transaction in PostgreSQL, which holds the state and decides. A message in
// the broker is only a request to make one attempt.
//
// docs/delivery-states.md has the table of the transitions this package
// implements, and the rules that hold in every state.
package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rboner/i-SCC/backend/internal/broker"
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

// Recipient is one message of a campaign, as the approval fixed it.
type Recipient struct {
	CustomerID int64
	Channel    string
	Address    string
	Subject    string // of an e-mail; empty for an SMS
	Body       string
}

// Message is what travels through the broker: "make attempt N of this row".
// It carries no address, no text and no state.
type Message struct {
	DeliveryID string `json:"delivery_id"`
	Channel    string `json:"channel"`
	AttemptNo  int    `json:"attempt_no"`
}

// deadLetter is the message for the dead letter queue. It says a little more,
// for whoever looks into that queue.
type deadLetter struct {
	Message
	Attempts  int    `json:"attempts"`
	LastError string `json:"last_error"`
}

// Enqueue writes a row for every recipient, with the message that asks for
// its first attempt, and sets the campaign to sending. It runs in the
// transaction of the approval, so that either all of it happens or none.
// now is the moment of the approval: every row has it as the time it was
// made, and is due at once.
func Enqueue(ctx context.Context, tx pgx.Tx, campaignID int64, recipients []Recipient, now time.Time) error {
	if len(recipients) == 0 {
		return errors.New("a campaign without a recipient cannot be sent")
	}
	tag, err := tx.Exec(ctx, "update campaigns set status = 'sending' where id = $1 and status = 'draft'", campaignID)
	if err != nil {
		return fmt.Errorf("set the campaign to sending: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("campaign %d is not a draft", campaignID)
	}
	for _, r := range recipients {
		var subject any
		if r.Subject != "" {
			subject = r.Subject
		}
		var id string
		err := tx.QueryRow(ctx,
			`insert into deliveries (campaign_id, customer_id, channel, address, subject, body, created_at, next_attempt_at)
			 values ($1, $2, $3, $4, $5, $6, $7, $7) returning id::text`,
			campaignID, r.CustomerID, r.Channel, r.Address, subject, r.Body, now).Scan(&id)
		if err != nil {
			// The customer, not the address: an error ends in a log.
			return fmt.Errorf("add the %s delivery of customer %d: %w", r.Channel, r.CustomerID, err)
		}
		message := Message{DeliveryID: id, Channel: r.Channel, AttemptNo: 1}
		if err := publish(ctx, tx, id, broker.Exchange, broker.SendQueue(r.Channel), message, nil); err != nil {
			return err
		}
	}
	return nil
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

// publish writes the outbox row for a message. The relay sends it later; the
// row is written in the transaction of the change that needs the message.
func publish(ctx context.Context, tx pgx.Tx, deliveryID, exchange, routingKey string, message any, deliverAt *time.Time) error {
	payload, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encode the message of %s: %w", deliveryID, err)
	}
	_, err = tx.Exec(ctx,
		"insert into outbox (delivery_id, exchange, routing_key, payload, deliver_at) values ($1, $2, $3, $4, $5)",
		deliveryID, exchange, routingKey, payload, deliverAt)
	if err != nil {
		return fmt.Errorf("write the outbox row of %s: %w", deliveryID, err)
	}
	return nil
}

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
	var state string
	var attemptNo int
	err = db.QueryRow(ctx, "select state, attempt_no from deliveries where id = $1", m.DeliveryID).Scan(&state, &attemptNo)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, true, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("look at delivery %s: %w", m.DeliveryID, err)
	}
	return attemptNo != m.AttemptNo || (state != Queued && state != RetryWait), false, nil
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

	var (
		state      string
		attempts   int
		attemptNo  int
		due        time.Time
		customerID int64
		paused     *time.Time
		c          Claim
		subject    *string
	)
	err = tx.QueryRow(ctx,
		`select d.state, d.attempts, d.attempt_no, d.next_attempt_at, d.customer_id, d.channel, d.address, d.subject, d.body,
		        (select paused_until from channel_state where channel = d.channel)
		 from deliveries d where d.id = $1 for update of d`, m.DeliveryID).
		Scan(&state, &attempts, &attemptNo, &due, &customerID, &c.Channel, &c.Address, &subject, &c.Body, &paused)
	if errors.Is(err, pgx.ErrNoRows) {
		return Claim{Outcome: Stale, Missing: true}, nil
	}
	if err != nil {
		return Claim{}, fmt.Errorf("read delivery %s: %w", m.DeliveryID, err)
	}
	if attemptNo != m.AttemptNo || (state != Queued && state != RetryWait) {
		return Claim{Outcome: Stale}, nil
	}

	// Consent is read here, right before the call, and from the one place
	// that defines who can be reached. The answer is empty for an address
	// that can be used. Otherwise it is why not, in the view's own word, or
	// AddressChanged when the customer no longer has this address: the row
	// must not say that consent was withdrawn when nobody withdrew it.
	var closed string
	err = tx.QueryRow(ctx,
		`select coalesce((select coalesce(unreachable_reason, '') from channel_reach
		                  where customer_id = $1 and channel = $2 and address = $3), $4)`,
		customerID, c.Channel, c.Address, AddressChanged).Scan(&closed)
	if err != nil {
		return Claim{}, fmt.Errorf("read the consent for delivery %s: %w", m.DeliveryID, err)
	}
	if closed != "" {
		// No call is made, so the number of calls stays what it was.
		skipped := attempt{id: m.DeliveryID, channel: c.Channel, attempts: attempts, attemptNo: attemptNo}
		if err := skipped.final(ctx, tx, Skipped, attempts, closed, false, now); err != nil {
			return Claim{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Claim{}, fmt.Errorf("skip delivery %s: %w", m.DeliveryID, err)
		}
		return Claim{Outcome: Closed}, nil
	}
	// A message that came before its row is due is early, also when the
	// channel is paused at that moment: a pause must not hide a broker that
	// does not hold its messages. The worker looks again when both are over,
	// the pause and the wait.
	early := due.After(now)
	if paused != nil && paused.After(now) {
		until := *paused
		if due.After(until) {
			until = due
		}
		return Claim{Outcome: Wait, Until: until, Early: early}, nil
	}
	if early {
		return Claim{Outcome: Wait, Until: due, Early: true}, nil
	}

	// A moment on the wall clock, like the one in the row, which a sweeper
	// compares with its own clock. A time of Go also carries a reading of
	// a clock that stands still while the machine sleeps, and a comparison
	// would use that one: Round(0) takes it away.
	c.LeaseUntil = now.Add(Lease).Round(0)
	err = tx.QueryRow(ctx,
		`update deliveries set state = 'sending', lease_token = gen_random_uuid(), lease_until = $2, last_attempt_at = $3
		 where id = $1 returning lease_token::text`, m.DeliveryID, c.LeaseUntil, now).Scan(&c.Token)
	if err != nil {
		return Claim{}, fmt.Errorf("claim delivery %s: %w", m.DeliveryID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Claim{}, fmt.Errorf("claim delivery %s: %w", m.DeliveryID, err)
	}
	if subject != nil {
		c.Subject = *subject
	}
	c.Outcome = Claimed
	return c, nil
}

// The kinds of a result of a call.
const (
	// Accepted: a 2xx. The provider has the message.
	Accepted = "accepted"
	// Retryable: a 5xx, or the connection was refused. Not accepted.
	Retryable = "retryable"
	// Unknown: no answer in time, or the answer was lost. The provider may
	// have the message.
	Unknown = "unknown"
	// RateLimited: a 429. The caller also pauses the channel.
	RateLimited = "rate_limited"
	// Permanent: a 4xx other than 429. A repeat would not change it.
	Permanent = "permanent"
)

// Result is what a call to the provider ended with.
type Result struct {
	Kind string
	// Error goes into last_error, for everything but Accepted.
	Error string
	// RetryAfter is what a 429 asked for.
	RetryAfter time.Duration
}

// Backoff says how long to wait before a repeat.
type Backoff struct {
	// Unit is one second outside of tests: the wait before repeat n is
	// between half of 2^n units and 2^n units.
	Unit time.Duration
	// Random returns a number from 0 up to 1 for the half that is random.
	Random func() float64
}

// wait returns the wait before repeat n. Half of it is fixed: a wait that is
// all random can come out as almost nothing, and five repeats would then be
// used up within a short outage.
func (b Backoff) wait(n int) time.Duration {
	whole := b.Unit << n
	return whole/2 + time.Duration(b.Random()*float64(whole/2))
}

// Finish writes the result of a call. Only the holder of the lease may: when
// the row is no longer in sending under this token, the lease was lost,
// nothing is written, and written is false.
func Finish(ctx context.Context, db DB, deliveryID, token string, r Result, now time.Time, b Backoff) (written bool, err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin the result of %s: %w", deliveryID, err)
	}
	defer rollback(ctx, tx)

	var row attempt
	err = tx.QueryRow(ctx,
		`select id::text, channel, attempts, attempt_no from deliveries
		 where id = $1 and state = 'sending' and lease_token = $2 for update`, deliveryID, token).
		Scan(&row.id, &row.channel, &row.attempts, &row.attemptNo)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read delivery %s: %w", deliveryID, err)
	}
	if err := row.end(ctx, tx, r, now, b); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("write the result of %s: %w", deliveryID, err)
	}
	return true, nil
}

// attempt is a row in the state sending, locked, whose attempt is over.
type attempt struct {
	id        string
	channel   string
	attempts  int
	attemptNo int
}

// end moves the row out of sending. This is the one place that decides which
// state follows, for a result of a call and for a lease that ran out alike.
func (a attempt) end(ctx context.Context, tx pgx.Tx, r Result, now time.Time, b Backoff) error {
	r.Error = text(r.Error)
	calls := a.attempts + 1
	maybe := r.Kind == Unknown
	switch {
	case r.Kind == Accepted:
		return a.final(ctx, tx, Sent, calls, "", false, now)
	case r.Kind == Permanent:
		// In whichever attempt it comes: a repeat would not change it, so it
		// does not go to the dead letter queue either.
		return a.final(ctx, tx, Failed, calls, r.Error, false, now)
	case r.Kind != Retryable && r.Kind != Unknown && r.Kind != RateLimited:
		return fmt.Errorf("delivery %s: unknown kind of result %q", a.id, r.Kind)
	case calls >= MaxCalls:
		if err := a.final(ctx, tx, Dead, calls, r.Error, maybe, now); err != nil {
			return err
		}
		letter := deadLetter{
			Message:   Message{DeliveryID: a.id, Channel: a.channel, AttemptNo: a.attemptNo},
			Attempts:  calls,
			LastError: r.Error,
		}
		return publish(ctx, tx, a.id, broker.DeadLetterExchange, broker.DeadLetterQueue(a.channel), letter, nil)
	}

	// The wait is at least what a 429 asked for. The moment is a whole
	// millisecond, because the header that makes the broker hold the message
	// carries no more: with a finer moment the message would be a little
	// early. It is rounded up, so that the row is never due before the
	// moment a Retry-After named.
	wait := b.wait(calls)
	if r.Kind == RateLimited && r.RetryAfter > wait {
		wait = r.RetryAfter
	}
	next := now.Add(wait)
	if whole := next.Truncate(time.Millisecond); !whole.Equal(next) {
		next = whole.Add(time.Millisecond)
	}
	_, err := tx.Exec(ctx,
		`update deliveries set state = 'retry_wait', attempts = $2, attempt_no = attempt_no + 1, next_attempt_at = $3,
		        last_error = $4, maybe_delivered = maybe_delivered or $5, lease_token = null, lease_until = null
		 where id = $1`, a.id, calls, next, r.Error, maybe)
	if err != nil {
		return fmt.Errorf("set delivery %s to retry_wait: %w", a.id, err)
	}
	message := Message{DeliveryID: a.id, Channel: a.channel, AttemptNo: a.attemptNo + 1}
	return publish(ctx, tx, a.id, broker.Exchange, broker.RetryQueue(a.channel), message, &next)
}

// final sets a final state, for the result of a call and for a row that is
// skipped at its claim. finished_at is written here and nowhere else.
func (a attempt) final(ctx context.Context, tx pgx.Tx, state string, calls int, lastError string, maybe bool, now time.Time) error {
	var reason any
	if lastError != "" {
		reason = lastError
	}
	_, err := tx.Exec(ctx,
		`update deliveries set state = $2, attempts = $3, last_error = coalesce($4, last_error), finished_at = $5,
		        maybe_delivered = maybe_delivered or $6, lease_token = null, lease_until = null
		 where id = $1`, a.id, state, calls, reason, now, maybe)
	if err != nil {
		return fmt.Errorf("set delivery %s to %s: %w", a.id, state, err)
	}
	return nil
}

// PauseChannel keeps every worker from calling the provider on a channel
// until a moment, after a 429. A pause is only ever made longer. It is a
// write of its own, not part of the result of the call that got the 429: it
// has to be written also when that call has lost its lease.
func PauseChannel(ctx context.Context, db Execer, channel string, until time.Time) error {
	_, err := db.Exec(ctx,
		"update channel_state set paused_until = greatest(coalesce(paused_until, $2), $2) where channel = $1", channel, until)
	if err != nil {
		return fmt.Errorf("pause the channel %s: %w", channel, err)
	}
	return nil
}

// SweepLeases ends the attempts whose lease ran out while they were in
// sending. The worker may have called the provider, so each counts as an
// attempt with an unknown result. It returns how many it ended; a caller
// runs it until that is zero.
func SweepLeases(ctx context.Context, db DB, now time.Time, b Backoff) (ended int, err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin the sweep: %w", err)
	}
	defer rollback(ctx, tx)

	// Rows that another sweeper has locked are passed over, so two workers
	// do not wait for each other here.
	rows, err := tx.Query(ctx,
		`select id::text, channel, attempts, attempt_no from deliveries
		 where state = 'sending' and lease_until < $1 order by lease_until limit 100 for update skip locked`, now)
	if err != nil {
		return 0, fmt.Errorf("find the leases that ran out: %w", err)
	}
	expired, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (attempt, error) {
		var a attempt
		err := row.Scan(&a.id, &a.channel, &a.attempts, &a.attemptNo)
		return a, err
	})
	if err != nil {
		return 0, fmt.Errorf("find the leases that ran out: %w", err)
	}
	for _, a := range expired {
		if err := a.end(ctx, tx, Result{Kind: Unknown, Error: "the lease ran out"}, now, b); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("end the sweep: %w", err)
	}
	return len(expired), nil
}

// CompleteCampaigns sets every campaign that is being sent and has no open
// row left to completed, and returns how many. A dead row does not keep a
// campaign open.
func CompleteCampaigns(ctx context.Context, db DB) (completed int, err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin the completion check: %w", err)
	}
	defer rollback(ctx, tx)

	// The campaign rows are locked first and the open rows counted after
	// that, in a statement of its own: a redrive locks the campaign too, so
	// it cannot put a row back to queued between the count and the update.
	rows, err := tx.Query(ctx, "select id from campaigns where status = 'sending' order by id for update")
	if err != nil {
		return 0, fmt.Errorf("lock the campaigns that are being sent: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, fmt.Errorf("lock the campaigns that are being sent: %w", err)
	}
	for _, id := range ids {
		tag, err := tx.Exec(ctx,
			`update campaigns set status = 'completed' where id = $1 and not exists (
			     select 1 from deliveries where campaign_id = $1 and state in ('queued', 'sending', 'retry_wait'))`, id)
		if err != nil {
			return 0, fmt.Errorf("complete campaign %d: %w", id, err)
		}
		completed += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("end the completion check: %w", err)
	}
	return completed, nil
}
