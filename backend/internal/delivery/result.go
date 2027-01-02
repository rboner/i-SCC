package delivery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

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

// next returns the moment of the next attempt, after so many calls. The wait
// is at least what a 429 asked for. The moment is a whole millisecond, because
// the header that makes the broker hold the message carries no more: with a
// finer moment the message would be a little early. It is rounded up, so that
// the row is never due before the moment a Retry-After named.
func (b Backoff) next(r Result, calls int, now time.Time) time.Time {
	wait := b.wait(calls)
	if r.Kind == RateLimited {
		wait = max(wait, r.RetryAfter)
	}
	next := now.Add(wait)
	if whole := next.Truncate(time.Millisecond); !whole.Equal(next) {
		return whole.Add(time.Millisecond)
	}
	return next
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

// attempt is a row that is locked, as far as the end of an attempt needs it.
type attempt struct {
	id        string
	channel   string
	attempts  int // the calls so far
	attemptNo int
}

// end moves the row out of sending. This is the one place that decides which
// state follows, for a result of a call and for a lease that ran out alike.
func (a attempt) end(ctx context.Context, tx pgx.Tx, r Result, now time.Time, b Backoff) error {
	if r.Error = text(r.Error); r.Error == "" && r.Kind != Accepted {
		// Without a word of its own the row would keep the reason of the call
		// before.
		r.Error = r.Kind
	}
	calls := a.attempts + 1
	switch r.Kind {
	case Accepted:
		return a.final(ctx, tx, Sent, calls, "", false, now)
	case Permanent:
		// In whichever attempt it comes: a repeat would not change it, so it
		// does not go to the dead letter queue either.
		return a.final(ctx, tx, Failed, calls, r.Error, false, now)
	case Retryable, Unknown, RateLimited:
		if calls >= MaxCalls {
			return a.giveUp(ctx, tx, r, calls, now)
		}
		return a.repeat(ctx, tx, r, calls, b.next(r, calls, now))
	}
	return fmt.Errorf("delivery %s: unknown kind of result %q", a.id, r.Kind)
}

// repeat asks for the next attempt.
func (a attempt) repeat(ctx context.Context, tx pgx.Tx, r Result, calls int, next time.Time) error {
	_, err := tx.Exec(ctx,
		`update deliveries set state = 'retry_wait', attempts = $2, attempt_no = attempt_no + 1, next_attempt_at = $3,
		        last_error = $4, maybe_delivered = maybe_delivered or $5, lease_token = null, lease_until = null
		 where id = $1`, a.id, calls, next, r.Error, r.Kind == Unknown)
	if err != nil {
		return fmt.Errorf("set delivery %s to retry_wait: %w", a.id, err)
	}
	message := Message{DeliveryID: a.id, Channel: a.channel, AttemptNo: a.attemptNo + 1}
	return publish(ctx, tx, a.id, broker.Exchange, broker.RetryQueue(a.channel), message, &next)
}

// giveUp puts the message into the dead letter queue after its last call.
func (a attempt) giveUp(ctx context.Context, tx pgx.Tx, r Result, calls int, now time.Time) error {
	if err := a.final(ctx, tx, Dead, calls, r.Error, r.Kind == Unknown, now); err != nil {
		return err
	}
	letter := deadLetter{
		Message:   Message{DeliveryID: a.id, Channel: a.channel, AttemptNo: a.attemptNo},
		Attempts:  calls,
		LastError: r.Error,
	}
	return publish(ctx, tx, a.id, broker.DeadLetterExchange, broker.DeadLetterQueue(a.channel), letter, nil)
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
//
// The migration makes the row of each channel. Should one be missing, it is
// made here: a pause that changed no row would pause nothing without a word.
func PauseChannel(ctx context.Context, db Execer, channel string, until time.Time) error {
	_, err := db.Exec(ctx,
		`insert into channel_state (channel, paused_until) values ($1, $2)
		 on conflict (channel) do update set paused_until = greatest(channel_state.paused_until, excluded.paused_until)`, channel, until)
	if err != nil {
		return fmt.Errorf("pause the channel %s: %w", channel, err)
	}
	return nil
}
