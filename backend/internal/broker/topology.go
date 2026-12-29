// Package broker holds what every process has to agree on about RabbitMQ:
// the names of the exchanges and queues, their arguments, and how a message
// is told to wait.
package broker

import (
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"
)

// The two exchanges. Both are durable and direct, and a routing key is the
// name of the queue it leads to.
const (
	// Exchange routes the keys send.<channel> and retry.<channel>.
	Exchange = "notifications"
	// DeadLetterExchange routes the keys dlq.<channel>.
	DeadLetterExchange = "notifications.dlx"
)

// The delivery channels. Each one has a send, a retry and a dead-letter queue
// of its own, so that an outage of one provider does not hold up the other.
const (
	SMS   = "sms"
	Email = "email"
)

var channels = []string{SMS, Email}

// SendQueue is the queue of first attempts for a delivery channel.
func SendQueue(channel string) string { return "send." + channel }

// RetryQueue is the queue of repeated attempts for a delivery channel.
func RetryQueue(channel string) string { return "retry." + channel }

// DeadLetterQueue is the queue of given-up messages for a delivery channel.
func DeadLetterQueue(channel string) string { return "dlq." + channel }

// Declare creates the two exchanges, the six queues and their bindings.
// Every process that uses the broker calls it when it starts.
//
// Declaring again with the same arguments changes nothing. The arguments of
// an existing queue cannot be changed: if one differs here, the broker closes
// the AMQP channel with an error, and the queue has to be deleted first.
//
// The dead-letter side is declared first. A work queue that has to dead-letter
// a message before its target exists keeps the message.
func Declare(ch *amqp.Channel) error {
	if err := declareExchange(ch, DeadLetterExchange); err != nil {
		return err
	}
	for _, channel := range channels {
		if err := declareQueue(ch, DeadLetterExchange, DeadLetterQueue(channel), deadLetterQueueArgs()); err != nil {
			return err
		}
	}

	if err := declareExchange(ch, Exchange); err != nil {
		return err
	}
	for _, channel := range channels {
		for _, queue := range []string{SendQueue(channel), RetryQueue(channel)} {
			if err := declareQueue(ch, Exchange, queue, workQueueArgs(channel)); err != nil {
				return err
			}
		}
	}
	return nil
}

// workQueueArgs are the arguments of a send or retry queue.
//
// Numbers are int32 on purpose. The client writes a Go int as a 32-bit field
// too, but silently cuts a larger value to fit, so no int goes into a table.
func workQueueArgs(channel string) amqp.Table {
	return amqp.Table{
		// Only a quorum queue holds a message until its delivery time.
		"x-queue-type": "quorum",
		// However many workers subscribe, one reads the queue. When it
		// goes away the next one takes over.
		"x-single-active-consumer": true,
		// Where a rejected message, and one the broker gives up on, goes.
		"x-dead-letter-exchange":    DeadLetterExchange,
		"x-dead-letter-routing-key": DeadLetterQueue(channel),
		// The queue keeps a dead-lettered message until the target queue
		// has confirmed it. The broker requires reject-publish for that.
		"x-dead-letter-strategy": "at-least-once",
		"x-overflow":             "reject-publish",
		// A full queue refuses the publish instead of dropping a message.
		"x-max-length": int32(100000),
		// The broker's own count of failed deliveries. It grows when a
		// channel or connection closes with the message unacknowledged.
		// Past the limit the broker dead-letters the message. This is not
		// the retry limit.
		"x-delivery-limit": int32(20),
	}
}

// deadLetterQueueArgs are the arguments of a dead-letter queue. It has no
// standing consumer. Only a command run by hand reads it, and a message that
// command puts back must never be dropped for having been delivered too often,
// so the delivery limit is switched off.
func deadLetterQueueArgs() amqp.Table {
	return amqp.Table{
		"x-queue-type":     "quorum",
		"x-delivery-limit": int32(-1),
	}
}

func declareExchange(ch *amqp.Channel, name string) error {
	// durable, not auto-deleted, not internal, wait for the broker's reply.
	if err := ch.ExchangeDeclare(name, amqp.ExchangeDirect, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare exchange %s: %w", name, err)
	}
	return nil
}

func declareQueue(ch *amqp.Channel, exchange, name string, args amqp.Table) error {
	// durable, not auto-deleted, not exclusive, wait for the broker's reply.
	if _, err := ch.QueueDeclare(name, true, false, false, false, args); err != nil {
		return fmt.Errorf("declare queue %s: %w", name, err)
	}
	if err := ch.QueueBind(name, name, exchange, false, nil); err != nil {
		return fmt.Errorf("bind queue %s to exchange %s: %w", name, exchange, err)
	}
	return nil
}
