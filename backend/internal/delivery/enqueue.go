package delivery

import (
	"context"
	"errors"
	"fmt"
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
	for _, r := range recipients {
		if err := enqueueOne(ctx, tx, campaignID, r, now); err != nil {
			return err
		}
	}
	return nil
}

func enqueueOne(ctx context.Context, tx pgx.Tx, campaignID int64, r Recipient, now time.Time) error {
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
	return publish(ctx, tx, id, broker.Exchange, broker.SendQueue(r.Channel), message, nil)
}
