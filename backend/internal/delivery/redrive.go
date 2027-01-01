package delivery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// ErrNoCampaign says that there is no campaign with this number.
var ErrNoCampaign = errors.New("there is no such campaign")

// Redrive puts every dead row of a campaign back to queued, with a message
// for its first attempt, and returns how many there were for each channel.
// It is one transaction, in which PostgreSQL alone decides: what lies in the
// dead letter queue is not asked, so a row whose message there was lost comes
// back too. internal/deadletter clears the queue afterwards.
//
// The key of a row stays the same. When the provider did accept one of the
// lost attempts, it answers "replayed" and nobody gets a second message.
func Redrive(ctx context.Context, db DB, campaignID int64, now time.Time) (map[string]int, error) {
	back := map[string]int{}
	err := inCampaign(ctx, db, campaignID, func(tx pgx.Tx) error {
		again, err := collect(tx.Query(ctx,
			`update deliveries set state = 'queued', attempt_no = attempt_no + 1, attempts = 0, next_attempt_at = $2, finished_at = null
			 where campaign_id = $1 and state = 'dead' returning id::text, channel, attempt_no`, campaignID, now))
		if err != nil {
			return fmt.Errorf("put the dead rows of campaign %d back: %w", campaignID, err)
		}
		if len(again) == 0 {
			return nil
		}
		ids := make([]string, len(again))
		for i, m := range again {
			ids[i] = m.DeliveryID
		}
		// A message for the dead letter queue that has not left yet would lie
		// there for a row that is alive again.
		if _, err := tx.Exec(ctx, "update outbox set published_at = $3 where exchange = $2 and published_at is null and delivery_id = any($1::uuid[])", ids, broker.DeadLetterExchange, now); err != nil {
			return fmt.Errorf("hold back the dead letters of campaign %d: %w", campaignID, err)
		}
		for _, m := range again {
			if err := publish(ctx, tx, m.DeliveryID, broker.Exchange, broker.SendQueue(m.Channel), m, nil); err != nil {
				return err
			}
			back[m.Channel]++
		}
		if _, err := tx.Exec(ctx, "update campaigns set status = 'sending' where id = $1 and status = 'completed'", campaignID); err != nil {
			return fmt.Errorf("set campaign %d back to sending: %w", campaignID, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return back, nil
}

// Republish asks again for the attempts of a campaign that have been due for
// longer than overdue, and returns how many for each channel. It is for
// messages that the broker lost: their rows stay open, and nothing else asks
// for them.
//
// The number of the attempt stays the same, so a message that was not lost
// after all does no harm: one of the two wins the claim and the other is
// stale. A row in sending is left to the sweeper, and one whose message still
// waits in the outbox to the relay.
func Republish(ctx context.Context, db DB, campaignID int64, overdue time.Duration, now time.Time) (map[string]int, error) {
	asked := map[string]int{}
	err := inCampaign(ctx, db, campaignID, func(tx pgx.Tx) error {
		for state, queue := range map[string]func(string) string{Queued: broker.SendQueue, RetryWait: broker.RetryQueue} {
			due, err := collect(tx.Query(ctx,
				`select d.id::text, d.channel, d.attempt_no from deliveries d
				 where d.campaign_id = $1 and d.state = $2 and d.next_attempt_at < $3
				   and not exists (select 1 from outbox o where o.delivery_id = d.id and o.published_at is null)
				 order by d.next_attempt_at`, campaignID, state, now.Add(-overdue)))
			if err != nil {
				return fmt.Errorf("find the overdue rows of campaign %d: %w", campaignID, err)
			}
			for _, m := range due {
				if err := publish(ctx, tx, m.DeliveryID, broker.Exchange, queue(m.Channel), m, nil); err != nil {
					return err
				}
				asked[m.Channel]++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return asked, nil
}

// inCampaign runs f in a transaction that has locked the row of a campaign,
// so that the check that completes a campaign does not run in between.
func inCampaign(ctx context.Context, db DB, id int64, f func(pgx.Tx) error) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin with campaign %d: %w", id, err)
	}
	defer rollback(ctx, tx)
	var found int64
	switch err := tx.QueryRow(ctx, "select id from campaigns where id = $1 for update", id).Scan(&found); {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNoCampaign
	case err != nil:
		return fmt.Errorf("lock campaign %d: %w", id, err)
	}
	if err := f(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("end with campaign %d: %w", id, err)
	}
	return nil
}

// collect reads the messages that a query returns: a row, its channel and
// the number of an attempt.
func collect(rows pgx.Rows, err error) ([]Message, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Message, error) {
		var m Message
		err := row.Scan(&m.DeliveryID, &m.Channel, &m.AttemptNo)
		return m, err
	})
}

// StillDead says whether a message in the dead letter queue belongs to a row
// that is still dead with the attempt the message names. Any other message
// there says nothing any more.
func StillDead(ctx context.Context, db Reader, m Message) (bool, error) {
	if !uuidForm.MatchString(m.DeliveryID) {
		return false, nil
	}
	// Compared here and not in the question: a message can name a number that
	// the column has no room for.
	var attemptNo int
	err := db.QueryRow(ctx, "select attempt_no from deliveries where id = $1 and state = 'dead'", m.DeliveryID).Scan(&attemptNo)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("look at the row of a dead letter: %w", err)
	}
	return attemptNo == m.AttemptNo, nil
}
