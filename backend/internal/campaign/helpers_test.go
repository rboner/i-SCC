package campaign_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

var now = time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)

// The two cities of the tests: the audience lives in the first.
var here, elsewhere = catalog.Cities[0], catalog.Cities[1]

// open returns a migrated database with seven customers:
//
//	1 Ayşe   phone A, e-mail a   consent for both
//	2 (none) phone B, e-mail b   consent for both, no first name
//	3 Can    phone A, e-mail c   the phone of customer 1; consent for both
//	4 Deniz  phone D, no e-mail  consent for the phone
//	5 Ece    phone E, e-mail e   consent withdrawn for the phone, never given for the e-mail
//	6 Efe    phone F, e-mail f   lives elsewhere; consent for both
//	7 Gül    phone G, e-mail c   lives elsewhere; the e-mail address of customer 3; consent for both
func open(t *testing.T) *pgx.Conn {
	t.Helper()
	conn, _ := openAt(t)
	return conn
}

// openAt returns that database and where it is, for a test that needs more
// than one connection.
func openAt(t *testing.T) (*pgx.Conn, string) {
	t.Helper()
	ctx := context.Background()
	database := testdb.New(t)
	conn := testdb.Connect(t, database)
	if err := store.Migrate(ctx, conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, sql := range []string{
		`insert into customers (id, first_name, last_name, birth_date, language, loyalty_tier, city, phone, email) values
		   (1, 'Ayşe', 'A', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110001', 'a@example.com'),
		   (2, null,   'B', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110002', 'b@example.com'),
		   (3, 'Can',  'C', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110001', 'c@example.com'),
		   (4, 'Deniz','D', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110004', null),
		   (5, 'Ece',  'E', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110005', 'e@example.com'),
		   (6, 'Efe',  'F', '1990-01-01', 'tr', 'standard', '` + elsewhere + `', '905321110006', 'f@example.com'),
		   (7, 'Gül',  'G', '1990-01-01', 'tr', 'standard', '` + elsewhere + `', '905321110007', 'c@example.com')`,
		`insert into channel_consents (channel, address, allowed) values
		   ('sms', '905321110001', true), ('sms', '905321110002', true), ('sms', '905321110004', true),
		   ('sms', '905321110005', false), ('sms', '905321110006', true), ('sms', '905321110007', true),
		   ('email', 'a@example.com', true), ('email', 'b@example.com', true), ('email', 'c@example.com', true), ('email', 'f@example.com', true)`,
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	return conn, database
}

// in is the rule "lives in one of these cities".
func in(cities ...string) segment.Segment {
	return segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
		{ID: "c1", Type: "attribute", Field: catalog.City, Operator: segment.In, Values: cities},
	}}}
}

var both = []string{broker.SMS, broker.Email}

// ready makes a campaign for the customers of the first city on both
// channels, with a text for each.
func ready(t *testing.T, conn *pgx.Conn) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := campaign.Create(ctx, conn, "a brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, nil, now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "Merhaba {{first_name}}, indirim başladı.", now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.Email, "{{first_name}}, size özel", "Merhaba {{first_name}}!", now); err != nil {
		t.Fatal(err)
	}
	return id
}

type sent struct {
	customer int64
	address  string
	subject  string
	body     string
}

// rows returns the rows an approval wrote for a channel, by customer.
func rows(t *testing.T, conn *pgx.Conn, id int64, channel string) []sent {
	t.Helper()
	r, err := conn.Query(context.Background(),
		"select customer_id, address, coalesce(subject, ''), body from deliveries where campaign_id = $1 and channel = $2 order by customer_id", id, channel)
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(r, func(row pgx.CollectableRow) (sent, error) {
		var s sent
		return s, row.Scan(&s.customer, &s.address, &s.subject, &s.body)
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func count(t *testing.T, conn *pgx.Conn, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// between is a connection on which something happens before the second
// question it is asked.
type between struct {
	*pgx.Conn
	asked int
	then  func()
}

func (b *between) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	b.asked++
	if b.asked == 2 {
		b.then()
	}
	return b.Conn.QueryRow(ctx, sql, args...)
}

// held locks the row of a campaign, as a request that is in the middle of
// its transaction does, and returns what lets it go.
func held(t *testing.T, conn *pgx.Conn, id int64) (release func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "select 1 from campaigns where id = $1 for update", id); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// waiting waits until n connections of this database wait for a lock.
func waiting(t *testing.T, database string, n int) {
	t.Helper()
	watch := testdb.Connect(t, database)
	var now int
	for range 100 {
		err := watch.QueryRow(context.Background(),
			"select count(*) from pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'").Scan(&now)
		if err != nil {
			t.Fatal(err)
		}
		if now >= n {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%d connections wait for a lock after five seconds, want %d", now, n)
}

// wrong says whether an error is about a request that cannot be taken as it is.
func wrong(err error) bool {
	var invalid *campaign.Invalid
	return errors.As(err, &invalid)
}

// nothingWritten fails the test when an approval that was refused left anything
// behind.
func nothingWritten(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	if n := count(t, conn, "select (select count(*) from deliveries) + (select count(*) from outbox) + (select count(*) from campaigns where status <> 'draft')"); n != 0 {
		t.Errorf("the refused approvals left %d rows, messages or campaigns that are not drafts", n)
	}
}

// openPool returns the database of open as one connection and as a pool, for
// a test whose caller goes away: a connection goes with its caller.
func openPool(t *testing.T) (*pgx.Conn, *pgxpool.Pool) {
	t.Helper()
	conn, database := openAt(t)
	pool, err := pgxpool.New(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return conn, pool
}

// approve opens a review and approves it, with everything it lists: the two
// clicks of a marketer.
func approve(ctx context.Context, db campaign.DB, id int64, everyone bool, at time.Time) (campaign.Approval, error) {
	r, err := campaign.OpenReview(ctx, db, id, 0, everyone, at)
	if err != nil {
		return campaign.Approval{}, err
	}
	return campaign.Approve(ctx, db, id, r.ID, true, at)
}

// review opens a review that a test looks at.
func review(t *testing.T, db campaign.DB, id int64) campaign.Review {
	t.Helper()
	r, err := campaign.OpenReview(context.Background(), db, id, 0, false, now)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// approved is the review that a campaign was approved from.
func approved(t *testing.T, conn *pgx.Conn, id int64) (review int64) {
	t.Helper()
	if err := conn.QueryRow(context.Background(), "select id from reviews where campaign_id = $1 and approved_at is not null", id).Scan(&review); err != nil {
		t.Fatal(err)
	}
	return review
}
