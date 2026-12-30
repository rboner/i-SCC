package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/provider"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// stage is what a worker needs around it: a migrated database with one
// customer who can be reached on both channels, a virtual host of the broker,
// and a provider without faults on a database of its own.
type stage struct {
	t      *testing.T
	conn   *pgx.Conn     // the database of the application
	record *pgxpool.Pool // the database of the provider
	vhost  string
	env    map[string]string
}

func newStage(t *testing.T) *stage {
	t.Helper()
	ctx := context.Background()
	database := testdb.New(t)
	s := &stage{t: t, conn: testdb.Connect(t, database), vhost: testbroker.New(t)}
	if err := store.Migrate(ctx, s.conn); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email) values (1, 'Test', '1990-01-01', 'tr', 'standard', '905321110001', 'one@example.com')",
		"insert into channel_consents (channel, address, allowed) values ('sms', '905321110001', true), ('email', 'one@example.com', true)",
	} {
		if _, err := s.conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if s.record, err = pgxpool.New(ctx, testdb.New(t)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.record.Close)
	if err := provider.CreateSchema(ctx, s.record); err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(provider.New(s.record, provider.Config{Limit: 100, RetryAfter: provider.RetryAfterSeconds}))
	t.Cleanup(web.Close)
	s.env = map[string]string{"DATABASE_URL": database, "AMQP_URL": s.vhost, "PROVIDER_URL": web.URL}
	return s
}

// work starts the worker and waits until it says that it runs. It returns
// what the worker writes, what it ends with, and the way to stop it.
func (s *stage) work() (out *lines, served chan error, stop context.CancelFunc) {
	s.t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	s.t.Cleanup(stop)
	out = &lines{}
	served = make(chan error, 1)
	go func() { served <- run(ctx, []string{"worker"}, env(s.env), out) }()
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(out.String(), "the worker runs"); time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-served:
			s.t.Fatalf("the worker ended before it ran: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("the worker did not say that it runs: %q", out.String())
		}
	}
	return out, served, stop
}

// approve does the last step of an approval, the only one there is so far:
// a row and its message for each of the customer's two addresses.
func (s *stage) approve() (campaign int64) {
	s.t.Helper()
	ctx := context.Background()
	if err := s.conn.QueryRow(ctx, "insert into campaigns (brief, status) values ('brief', 'draft') returning id").Scan(&campaign); err != nil {
		s.t.Fatal(err)
	}
	tx, err := s.conn.Begin(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	recipients := []delivery.Recipient{
		{CustomerID: 1, Channel: "sms", Address: "905321110001", Body: "hello"},
		{CustomerID: 1, Channel: "email", Address: "one@example.com", Subject: "Offer", Body: "hello"},
	}
	if err := delivery.Enqueue(ctx, tx, campaign, recipients, time.Now()); err != nil {
		s.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		s.t.Fatal(err)
	}
	return campaign
}
