package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// Recipient is one message of a campaign, as the approval fixed it.
type Recipient struct {
	CustomerID int64
	Channel    string
	Address    string
	Subject    string // of an e-mail; empty for an SMS
	Body       string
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
	for part := range slices.Chunk(recipients, atOnce) {
		ids, err := addRows(ctx, tx, campaignID, part, now)
		if err != nil {
			return err
		}
		if err := addLetters(ctx, tx, ids, part); err != nil {
			return err
		}
	}
	return nil
}

// atOnce is how many rows are sent to PostgreSQL before the answers are read. A
// person waits for the approval, and with a wait for each of two rows for each
// recipient ten thousand messages took more than five seconds.
const atOnce = 1000

// addRows writes a delivery for each recipient and returns the ids in the order
// of the recipients.
func addRows(ctx context.Context, tx pgx.Tx, campaignID int64, recipients []Recipient, now time.Time) ([]string, error) {
	ids := make([]string, len(recipients))
	var rows pgx.Batch
	for i, r := range recipients {
		var subject any
		if r.Subject != "" {
			subject = r.Subject
		}
		rows.Queue(
			`insert into deliveries (campaign_id, customer_id, channel, address, subject, body, created_at, next_attempt_at)
			 values ($1, $2, $3, $4, $5, $6, $7, $7) returning id::text`,
			campaignID, r.CustomerID, r.Channel, r.Address, subject, r.Body, now).QueryRow(func(row pgx.Row) error {
			if err := row.Scan(&ids[i]); err != nil {
				// The customer, not the address: an error ends in a log.
				return fmt.Errorf("add the %s delivery of customer %d: %w", r.Channel, r.CustomerID, err)
			}
			return nil
		})
	}
	return ids, tx.SendBatch(ctx, &rows).Close()
}

// addLetters writes the message that asks for the first attempt of each row.
func addLetters(ctx context.Context, tx pgx.Tx, ids []string, recipients []Recipient) error {
	var letters pgx.Batch
	for i, r := range recipients {
		payload, err := json.Marshal(Message{DeliveryID: ids[i], Channel: r.Channel, AttemptNo: 1})
		if err != nil {
			return fmt.Errorf("encode the message of %s: %w", ids[i], err)
		}
		letters.Queue(insertLetter, ids[i], broker.Exchange, broker.SendQueue(r.Channel), payload, nil)
	}
	if err := tx.SendBatch(ctx, &letters).Close(); err != nil {
		return fmt.Errorf("write the outbox rows of %d deliveries: %w", len(ids), err)
	}
	return nil
}
