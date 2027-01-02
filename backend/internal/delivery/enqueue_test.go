package delivery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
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

// More recipients than go to PostgreSQL at once: each has their own row and
// message, with their own text, and the messages are in the order of the list.
func TestALargeCampaignIsEnqueuedWhole(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	recipients := make([]Recipient, 2*atOnce+1)
	for i := range recipients {
		recipients[i] = Recipient{CustomerID: 1, Channel: broker.SMS, Address: fmt.Sprintf("9053%08d", i), Body: fmt.Sprintf("text %d", i)}
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := Enqueue(ctx, tx, campaign, recipients, t0); err != nil {
		t.Fatal(err)
	}
	var rows, wrong int
	err = tx.QueryRow(ctx,
		`select count(*), count(*) filter (where d.body <> 'text ' || (o.place - 1) or d.address <> '9053' || lpad((o.place - 1)::text, 8, '0') or o.payload->>'delivery_id' <> d.id::text)
		 from deliveries d join (select *, row_number() over (order by id) as place from outbox) o on o.delivery_id = d.id where d.campaign_id = $1`, campaign).Scan(&rows, &wrong)
	if err != nil || rows != len(recipients) || wrong != 0 {
		t.Errorf("%d rows with a message, %d of them mixed up, %v; want %d and none", rows, wrong, err, len(recipients))
	}
}

// counted is a transaction that counts how often it waits for PostgreSQL.
type counted struct {
	pgx.Tx
	waits int
}

func (tx *counted) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tx.waits++
	return tx.Tx.Exec(ctx, sql, args...)
}

func (tx *counted) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	tx.waits++
	return tx.Tx.QueryRow(ctx, sql, args...)
}

func (tx *counted) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	tx.waits++
	return tx.Tx.SendBatch(ctx, b)
}

// The person who approves waits for this. A wait for each row is a second for
// every three thousand of them.
func TestAnApprovalDoesNotWaitForEachRow(t *testing.T) {
	ctx := context.Background()
	conn, campaign := open(t)
	recipients := make([]Recipient, 200)
	for i := range recipients {
		recipients[i] = Recipient{CustomerID: 1, Channel: broker.SMS, Address: fmt.Sprintf("9053%08d", i), Body: "hello"}
	}
	begun, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tx := &counted{Tx: begun}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := Enqueue(ctx, tx, campaign, recipients, t0); err != nil {
		t.Fatal(err)
	}
	if tx.waits != 3 {
		t.Errorf("%d waits for 200 recipients, want one for the campaign, one for the rows and one for the messages", tx.waits)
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
	// The same address twice, which the table does not take. It is the second
	// customer whose row fails, and not the first or the last.
	if _, err := tx.Exec(ctx, "insert into customers (id, last_name, birth_date, language, loyalty_tier) select n, 'Test', '1990-01-01', 'tr', 'standard' from generate_series(41, 43) n"); err != nil {
		t.Fatal(err)
	}
	twice := []Recipient{
		{CustomerID: 41, Channel: broker.SMS, Address: phone, Body: "hello"},
		{CustomerID: 42, Channel: broker.SMS, Address: phone, Body: "hello"},
		{CustomerID: 43, Channel: broker.SMS, Address: "905321110009", Body: "hello"},
	}
	err = Enqueue(ctx, tx, campaign, twice, t0)
	if err == nil {
		t.Fatal("an address was enqueued twice for one campaign")
	}
	if said := err.Error(); strings.Contains(said, phone) || !strings.Contains(said, "customer 42") {
		t.Errorf("the error is %q, want the customer and not the address", said)
	}
}
