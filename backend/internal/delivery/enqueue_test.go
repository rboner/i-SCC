package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

func TestEnqueueWritesARowAndItsMessageForEveryRecipient(t *testing.T) {
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone, toMail)

	for i, channel := range []string{broker.SMS, broker.Email} {
		r := read(t, conn, ids[i])
		if r.state != Queued || r.attempts != 0 || r.attemptNo != 1 || r.maybe || !r.due.Equal(t0) || r.finished != nil || r.token != nil {
			t.Errorf("the %s row after the approval: %+v", channel, r)
		}
		letters := outbox(t, conn, ids[i])
		if len(letters) != 1 {
			t.Fatalf("the %s row has %d messages, want 1", channel, len(letters))
		}
		want := Message{DeliveryID: ids[i], Channel: channel, AttemptNo: 1}
		if l := letters[0]; l.exchange != broker.Exchange || l.routingKey != broker.SendQueue(channel) || l.message.Message != want || l.deliverAt != nil {
			t.Errorf("the message of the %s row: %+v", channel, l)
		}
	}
	if got := status(t, conn, campaign); got != "sending" {
		t.Errorf("the campaign is %s, want sending", got)
	}

	// The same campaign cannot be approved a second time.
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Another address, so that only the state of the campaign stands in the way.
	later := Recipient{CustomerID: 1, Channel: broker.SMS, Address: "905321110002", Body: "hello"}
	if err := Enqueue(ctx, tx, campaign, []Recipient{later}, t0); err == nil {
		t.Error("a campaign that is being sent was enqueued again")
	}
}

// Either every row and every message is written, or nothing is.
func TestEnqueueIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	try := func(what string, before string, recipients ...Recipient) {
		t.Helper()
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if before != "" {
			if _, err := tx.Exec(ctx, before); err != nil {
				t.Fatal(err)
			}
		}
		if err := Enqueue(ctx, tx, campaign, recipients, t0); err == nil {
			t.Errorf("%s: Enqueue reported no error", what)
		}
		_ = tx.Rollback(ctx)
		var rows, letters int
		if err := conn.QueryRow(ctx, "select (select count(*) from deliveries), (select count(*) from outbox)").Scan(&rows, &letters); err != nil {
			t.Fatal(err)
		}
		if rows != 0 || letters != 0 || status(t, conn, campaign) != "draft" {
			t.Errorf("%s: %d rows and %d messages are left, and the campaign is %s", what, rows, letters, status(t, conn, campaign))
		}
	}
	try("no recipient", "")
	try("one address twice", "", toPhone, toPhone)
	// The message cannot be written: the row and the state of the campaign
	// must not stay without it.
	try("an outbox that cannot be written", "alter table outbox rename to outbox_gone", toPhone, toMail)
}

// What one line of SQL can say about a delivery, the table says itself.
func TestTheDatabaseKeepsTheShapeOfADelivery(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	ids := enqueue(t, conn, campaign, toPhone)
	const (
		checkViolation  = "23514"
		uniqueViolation = "23505"
	)
	refused := func(what, code, sql string, args ...any) {
		t.Helper()
		_, err := conn.Exec(ctx, sql, args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != code {
			t.Errorf("%s: %v, want the database to refuse it with %s", what, err, code)
		}
	}
	refused("a second row for one address in one campaign", uniqueViolation,
		"insert into deliveries (campaign_id, customer_id, channel, address, body, next_attempt_at) values ($1, 1, 'sms', $2, 'again', now())", campaign, phone)
	refused("a seventh call", checkViolation, "update deliveries set attempts = 7 where id = $1", ids[0])
	refused("an attempt number of zero", checkViolation, "update deliveries set attempt_no = 0 where id = $1", ids[0])
	refused("a state that does not exist", checkViolation, "update deliveries set state = 'lost' where id = $1", ids[0])
	refused("a final state without its time", checkViolation, "update deliveries set state = 'sent' where id = $1", ids[0])
	refused("an open state with the time of an end", checkViolation, "update deliveries set finished_at = now() where id = $1", ids[0])
	refused("sending without a lease", checkViolation, "update deliveries set state = 'sending' where id = $1", ids[0])
	refused("a lease without sending", checkViolation, "update deliveries set lease_token = gen_random_uuid(), lease_until = now() where id = $1", ids[0])
	refused("a lease without its end", checkViolation, "update deliveries set state = 'sending', lease_token = gen_random_uuid() where id = $1", ids[0])
	refused("an SMS with a subject", checkViolation, "update deliveries set subject = 'Offer' where id = $1", ids[0])
	refused("a channel that does not exist", checkViolation, "update deliveries set channel = 'push' where id = $1", ids[0])
	refused("a pause for a channel that does not exist", checkViolation, "insert into channel_state (channel) values ('push')")
}

// An error ends in a log, and a log is no place for a phone number or an
// e-mail address: an error of Enqueue names the customer.
func TestAnErrorOfEnqueueNamesNoAddress(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The same address twice, which the table does not take.
	twice := []Recipient{
		{CustomerID: 1, Channel: broker.SMS, Address: phone, Body: "hello"},
		{CustomerID: 1, Channel: broker.SMS, Address: phone, Body: "hello"},
	}
	err = Enqueue(ctx, tx, campaign, twice, t0)
	if err == nil {
		t.Fatal("an address was enqueued twice for one campaign")
	}
	if said := err.Error(); strings.Contains(said, phone) || !strings.Contains(said, "customer 1") {
		t.Errorf("the error is %q, want the customer and not the address", said)
	}
}
