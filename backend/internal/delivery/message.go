package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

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
