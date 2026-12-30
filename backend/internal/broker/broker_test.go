package broker_test

// These tests run against a real RabbitMQ, the one `make test` starts.
// Three of them are the proofs the design asked for before any sending code
// is written: a delayed message waits, a rejected message reaches the
// dead-letter queue, and the delivery time travels as a 64-bit number.

import (
	"context"
	"os"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// An undelayed message took 2 to 4 ms from publish to receipt when these
// tests were written. A second leaves room for a busy machine.
const promptly = time.Second

// open connects to the test broker, declares the topology and returns an AMQP
// channel in confirm mode. Without a broker the test fails. It does not skip:
// a skipped test looks like a passed one.
func open(t *testing.T) *amqp.Channel {
	t.Helper()
	url := os.Getenv("TEST_AMQP_URL")
	if url == "" {
		t.Fatal("TEST_AMQP_URL is not set. These tests need a real RabbitMQ; `make test` starts one.")
	}
	conn, err := amqp.Dial(url)
	if err != nil {
		t.Fatalf("connect to RabbitMQ: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close the connection: %v", err)
		}
	})
	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("open an AMQP channel: %v", err)
	}
	if err := broker.Declare(ch); err != nil {
		t.Fatalf("declare the topology: %v", err)
	}
	if err := ch.Confirm(false); err != nil {
		t.Fatalf("switch on publisher confirms: %v", err)
	}
	return ch
}

// purge empties a queue and returns how many messages it held.
func purge(t *testing.T, ch *amqp.Channel, queue string) int {
	t.Helper()
	n, err := ch.QueuePurge(queue, false)
	if err != nil {
		t.Fatalf("purge %s: %v", queue, err)
	}
	return n
}

// publish sends a persistent message and waits until the broker has confirmed it.
func publish(t *testing.T, ch *amqp.Channel, exchange, key, body string, headers amqp.Table) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	confirmation, err := ch.PublishWithDeferredConfirmWithContext(ctx, exchange, key, true, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent,
		Headers:      headers,
		Body:         []byte(body),
	})
	if err != nil {
		t.Fatalf("publish %q to %s: %v", body, key, err)
	}
	acked, err := confirmation.WaitContext(ctx)
	if err != nil {
		t.Fatalf("wait for the broker to confirm %q: %v", body, err)
	}
	if !acked {
		t.Fatalf("the broker refused %q", body)
	}
}

// consume subscribes to a queue with manual acknowledgement.
func consume(t *testing.T, ch *amqp.Channel, queue string) <-chan amqp.Delivery {
	t.Helper()
	deliveries, err := ch.Consume(queue, "", false, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume from %s: %v", queue, err)
	}
	return deliveries
}

// receive waits for the next message and checks that it is the expected one.
func receive(t *testing.T, deliveries <-chan amqp.Delivery, want string, within time.Duration) amqp.Delivery {
	t.Helper()
	select {
	case d, open := <-deliveries:
		if !open {
			t.Fatalf("the consumer was closed while waiting for %q", want)
		}
		if got := string(d.Body); got != want {
			t.Fatalf("received %q, want %q", got, want)
		}
		return d
	case <-time.After(within):
		t.Fatalf("%q did not arrive within %v", want, within)
	}
	return amqp.Delivery{}
}

func ack(t *testing.T, d amqp.Delivery) {
	t.Helper()
	if err := d.Ack(false); err != nil {
		t.Fatalf("acknowledge %q: %v", d.Body, err)
	}
}

func TestDeclareTwiceAndEveryKeyReachesItsQueue(t *testing.T) {
	ch := open(t) // the first Declare

	if err := broker.Declare(ch); err != nil {
		t.Fatalf("second Declare on the same topology: %v", err)
	}

	routes := []struct{ exchange, queue string }{
		{broker.Exchange, broker.SendQueue(broker.SMS)},
		{broker.Exchange, broker.SendQueue(broker.Email)},
		{broker.Exchange, broker.RetryQueue(broker.SMS)},
		{broker.Exchange, broker.RetryQueue(broker.Email)},
		{broker.DeadLetterExchange, broker.DeadLetterQueue(broker.SMS)},
		{broker.DeadLetterExchange, broker.DeadLetterQueue(broker.Email)},
	}
	for _, r := range routes {
		purge(t, ch, r.queue)
		publish(t, ch, r.exchange, r.queue, "route", nil)
		if n := purge(t, ch, r.queue); n != 1 {
			t.Errorf("a message published to %s with key %s: queue %s held %d messages, want 1", r.exchange, r.queue, r.queue, n)
		}
	}
}

// The exchanges and queues as the design states them, written out a second
// time on purpose and not taken from the package. The broker compares a
// declaration with what exists and refuses it when one argument differs or is
// missing, so this test fails when Declare created anything else.
//
// It shows that the arguments are set, not what they do. Only the dead-letter
// arguments and the queue type have a test of their effect so far.
func TestExchangesAndQueuesAreDeclaredAsDesigned(t *testing.T) {
	ch := open(t)

	work := func(channel string) amqp.Table {
		return amqp.Table{
			"x-queue-type":              "quorum",
			"x-single-active-consumer":  true,
			"x-dead-letter-exchange":    "notifications.dlx",
			"x-dead-letter-routing-key": "dlq." + channel,
			"x-dead-letter-strategy":    "at-least-once",
			"x-overflow":                "reject-publish",
			"x-max-length":              int32(100000),
			"x-delivery-limit":          int32(20),
		}
	}
	dead := amqp.Table{
		"x-queue-type":     "quorum",
		"x-delivery-limit": int32(-1),
	}
	queues := []struct {
		name string
		args amqp.Table
	}{
		{"send.sms", work("sms")},
		{"retry.sms", work("sms")},
		{"send.email", work("email")},
		{"retry.email", work("email")},
		{"dlq.sms", dead},
		{"dlq.email", dead},
	}

	// A refused declaration closes the AMQP channel, so the first difference
	// ends the test. A passive declaration creates nothing: it comes first, so
	// that the declaration after it cannot create what Declare left out.
	for _, exchange := range []string{"notifications", "notifications.dlx"} {
		if err := ch.ExchangeDeclarePassive(exchange, "direct", true, false, false, false, nil); err != nil {
			t.Fatalf("exchange %s does not exist: %v", exchange, err)
		}
		if err := ch.ExchangeDeclare(exchange, "direct", true, false, false, false, nil); err != nil {
			t.Fatalf("exchange %s is not a durable direct exchange: %v", exchange, err)
		}
	}
	for _, q := range queues {
		if _, err := ch.QueueDeclarePassive(q.name, true, false, false, false, nil); err != nil {
			t.Fatalf("queue %s does not exist: %v", q.name, err)
		}
		if _, err := ch.QueueDeclare(q.name, true, false, false, false, q.args); err != nil {
			t.Fatalf("queue %s does not have the designed arguments: %v", q.name, err)
		}
	}
}

// Proof 1. The queue is a quorum queue with a single active consumer; the
// test above checks that it has that argument. No document says that a
// delivery time works together with it.
//
// The broker releases the message by its own clock, and this test reads
// another one. Where one of them is being corrected, a message can be early by
// some milliseconds: 25 were seen once, and 2 twice. early allows for that. A
// message that is not held at all comes three seconds early.
func TestDelayedMessageDoesNotArriveEarly(t *testing.T) {
	const early = 200 * time.Millisecond
	ch := open(t)
	queue := broker.RetryQueue(broker.SMS)
	purge(t, ch, queue)
	deliveries := consume(t, ch, queue)

	// Control: without the header the same path delivers at once. So a late
	// arrival below is the broker waiting, not the consumer being slow.
	publish(t, ch, broker.Exchange, queue, "undelayed", nil)
	ack(t, receive(t, deliveries, "undelayed", promptly))

	const delay = 3 * time.Second
	due := time.Now().Add(delay)
	publish(t, ch, broker.Exchange, queue, "delayed", broker.DeliverAt(due))
	d := receive(t, deliveries, "delayed", delay+5*time.Second)
	arrived := time.Now()
	ack(t, d)

	// The header carries whole milliseconds, so compare with what was sent.
	// go test shows the line with -v, or when the test fails.
	sent := time.UnixMilli(due.UnixMilli())
	t.Logf("the message arrived %v after its delivery time", arrived.Sub(sent))
	if arrived.Before(sent.Add(-early)) {
		t.Fatalf("the message arrived %v before its delivery time, and %v are allowed for two clocks", sent.Sub(arrived), early)
	}
}

// Proof 2.
func TestRejectedMessageReachesTheDeadLetterQueue(t *testing.T) {
	ch := open(t)
	work, dead := broker.SendQueue(broker.SMS), broker.DeadLetterQueue(broker.SMS)
	purge(t, ch, work)
	purge(t, ch, dead)

	publish(t, ch, broker.Exchange, work, "rejected", nil)
	d := receive(t, consume(t, ch, work), "rejected", promptly)
	if err := d.Reject(false); err != nil {
		t.Fatalf("reject: %v", err)
	}

	// Nothing publishes to the dead-letter queue in this test, so a message
	// there can only have come from the work queue.
	ack(t, receive(t, consume(t, ch, dead), "rejected", 5*time.Second))
}

// Proof 3. A consumer sees a header with the type it had on the wire: the
// client reads a 32-bit field as int32 and a 64-bit field as int64.
func TestDeliveryTimeTravelsAsInt64(t *testing.T) {
	ch := open(t)
	queue := broker.RetryQueue(broker.Email)
	purge(t, ch, queue)
	deliveries := consume(t, ch, queue)

	due := time.Now().Add(200 * time.Millisecond)
	publish(t, ch, broker.Exchange, queue, "typed", broker.DeliverAt(due))
	d := receive(t, deliveries, "typed", 5*time.Second)
	ack(t, d)

	got, isInt64 := d.Headers[broker.DeliveryTimeHeader].(int64)
	if !isInt64 {
		t.Fatalf("header %s arrived as %T (%v), want int64", broker.DeliveryTimeHeader, d.Headers[broker.DeliveryTimeHeader], d.Headers[broker.DeliveryTimeHeader])
	}
	if want := due.UnixMilli(); got != want {
		t.Fatalf("header %s is %d, want %d", broker.DeliveryTimeHeader, got, want)
	}
}
