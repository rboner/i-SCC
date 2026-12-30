package broker

import (
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// DeliveryTimeHeader is the message header that makes a quorum queue hold a
// message: the queue accepts and stores it at once, and hands it to a
// consumer no earlier than the time in the header. RabbitMQ 4.4 and later.
const DeliveryTimeHeader = "x-opt-delivery-time"

// DeliverAt returns the headers of a message that must not reach a consumer
// before t.
//
// The value is Unix time in milliseconds and has to be an int64. The client
// writes a Go int as a 32-bit field and cuts the value to fit without an
// error. Tried once: the consumer received such a message at once, with a
// negative int32 in the header.
func DeliverAt(t time.Time) amqp.Table {
	return amqp.Table{DeliveryTimeHeader: t.UnixMilli()}
}
