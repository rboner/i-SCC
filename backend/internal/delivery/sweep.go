package delivery

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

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
