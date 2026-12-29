package seed_test

// These tests run against a real PostgreSQL, the one `make test` starts.

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/address"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/seed"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

var day = time.Date(2027, 1, 2, 9, 30, 0, 0, time.UTC)

// seeded returns a connection to a new database with the schema and the seed.
func seeded(t *testing.T, now time.Time) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	conn := testdb.Connect(t, testdb.New(t))
	if err := store.Migrate(ctx, conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	did, err := seed.Run(ctx, conn, now)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !did {
		t.Fatal("Run on an empty database said that it did nothing")
	}
	return conn
}

func one[T any](t *testing.T, conn *pgx.Conn, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := conn.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// fingerprints reduces each table to one value that changes with any row.
func fingerprints(t *testing.T, conn *pgx.Conn) map[string]string {
	t.Helper()
	return map[string]string{
		"customers": one[string](t, conn, "select md5(string_agg(c::text, '|' order by id)) from customers c"),
		"consents":  one[string](t, conn, "select md5(string_agg(c::text, '|' order by channel, address)) from channel_consents c"),
		"events":    one[string](t, conn, "select md5(string_agg(e::text, '|' order by id)) from customer_events e"),
	}
}

func TestTheSeedIsTheSameEveryTime(t *testing.T) {
	first := fingerprints(t, seeded(t, day))
	second := fingerprints(t, seeded(t, day))
	for table, want := range first {
		if second[table] != want {
			t.Errorf("%s differ between two runs of the seed for the same day", table)
		}
	}
}

func TestOnlyTheEventsMoveWithTheDay(t *testing.T) {
	a, b := seeded(t, day), seeded(t, day.AddDate(0, 0, 10))
	fa, fb := fingerprints(t, a), fingerprints(t, b)
	if fa["customers"] != fb["customers"] || fa["consents"] != fb["consents"] {
		t.Error("customers or consent differ when the seed runs on another day")
	}
	const newest = "select max(occurred_at) from customer_events"
	if moved := one[time.Time](t, b, newest).Sub(one[time.Time](t, a, newest)); moved != 10*24*time.Hour {
		t.Errorf("the newest event moved by %v when the seed ran ten days later, want ten days", moved)
	}
}

func TestTheSeedRunsOnce(t *testing.T) {
	conn := seeded(t, day)
	before := fingerprints(t, conn)
	did, err := seed.Run(context.Background(), conn, day.AddDate(0, 0, 3))
	if err != nil {
		t.Fatal(err)
	}
	if did {
		t.Error("a second Run said that it seeded")
	}
	for table, want := range before {
		if fingerprints(t, conn)[table] != want {
			t.Errorf("%s changed in a second Run", table)
		}
	}
}

func TestTheSeedHasWhatTheDesignAsksFor(t *testing.T) {
	conn := seeded(t, day)
	count := func(sql string, args ...any) int { return one[int](t, conn, sql, args...) }

	if n := count("select count(*) from customers"); n != seed.Customers {
		t.Errorf("%d customers, want %d", n, seed.Customers)
	}
	atLeastOne := map[string]string{
		"a customer without a first name": "select count(*) from customers where first_name is null",
		"a customer without a city":       "select count(*) from customers where city is null",
		"a customer without a phone":      "select count(*) from customers where phone is null",
		"a customer without an e-mail":    "select count(*) from customers where email is null",
		"a first name of 30 letters":      "select count(*) from customers where length(first_name) >= 30",
		"a phone that is refused":         "select count(*) from channel_consents where channel = 'sms' and not allowed",
		"a phone without a consent row":   "select count(*) from customers c where phone is not null and not exists (select from channel_consents where channel = 'sms' and address = c.phone)",
	}
	for what, sql := range atLeastOne {
		if count(sql) == 0 {
			t.Errorf("the seed lacks %s", what)
		}
	}
	if n := count("select count(*) from (select phone from customers where phone is not null group by phone having count(*) > 1) shared"); n < 20 {
		t.Errorf("%d phones are shared by two customers, want at least 20", n)
	}

	// Only values of the catalogue.
	outside := map[string]string{
		"city":         "select count(*) from customers where city is not null and city <> all($1)",
		"loyalty tier": "select count(*) from customers where loyalty_tier <> all($1)",
		"language":     "select count(*) from customers where language <> all($1)",
		"category":     "select count(*) from customer_events where category is not null and category <> all($1)",
	}
	values := map[string][]string{"city": catalog.Cities, "loyalty tier": catalog.LoyaltyTiers, "language": catalog.Languages, "category": catalog.Categories}
	for what, sql := range outside {
		if n := count(sql, values[what]); n != 0 {
			t.Errorf("%d rows have a %s that is not in the catalogue", n, what)
		}
	}

	// What a customer has spent in all covers what the same customer paid in the events.
	if n := count(`select count(*) from customers c where lifetime_spend_try <
		(select coalesce(sum(amount_try), 0) from customer_events e where e.customer_id = c.id and e.type = 'purchase')`); n != 0 {
		t.Errorf("%d customers have spent less in all than their own purchases add up to", n)
	}

	// Every event lies in the days before the seed, none after it.
	if n := count("select count(*) from customer_events where occurred_at > $1 or occurred_at <= $2", day, day.AddDate(0, 0, -seed.EventDays)); n != 0 {
		t.Errorf("%d events are outside the %d days before the seed", n, seed.EventDays)
	}
}

// What is stored is what the package address returns for it. The checks of
// the database hold only the shape, so the seed has to hold the rest.
func TestTheSeedStoresAddressesInTheirNormalForm(t *testing.T) {
	conn := seeded(t, day)
	ctx := context.Background()
	check := func(sql string, normalise func(string) (string, bool)) {
		rows, err := conn.Query(ctx, sql)
		if err != nil {
			t.Fatal(err)
		}
		stored, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		if len(stored) == 0 {
			t.Fatalf("%s returned nothing", sql)
		}
		for _, s := range stored {
			if normal, ok := normalise(s); !ok || normal != s {
				t.Fatalf("%q is stored, but its normal form is %q (ok: %v)", s, normal, ok)
			}
		}
	}
	check("select phone from customers where phone is not null", address.Phone)
	check("select email from customers where email is not null", address.Email)
	check("select address from channel_consents where channel = 'sms'", address.Phone)
	check("select address from channel_consents where channel = 'email'", address.Email)
}

// The design wants one audience that needs only attributes and reaches about
// 300 people on each channel, for a demonstration that should stay small:
// silver members in Ankara and İzmir.
func TestTheSmallAudienceReachesAboutThreeHundredPerChannel(t *testing.T) {
	conn := seeded(t, day)
	if !slices.Contains(catalog.Cities, "Ankara") || !slices.Contains(catalog.Cities, "İzmir") || !slices.Contains(catalog.LoyaltyTiers, "silver") {
		t.Fatal("the catalogue no longer has the values of the small audience")
	}
	for _, channel := range []string{"sms", "email"} {
		n := one[int](t, conn, `
			select count(distinct r.address)
			from channel_reach r join customers c on c.id = r.customer_id
			where r.channel = $1 and r.unreachable_reason is null
			and c.city in ('Ankara', 'İzmir') and c.loyalty_tier = 'silver'`, channel)
		t.Logf("the small audience reaches %d addresses by %s", n, channel)
		if n < 250 || n > 350 {
			t.Errorf("the small audience reaches %d addresses by %s, want 250 to 350", n, channel)
		}
	}
}

// The rule "added to the cart and did not buy" looks at what came after the
// last time something went into the cart. The seed builds a group for each of
// the three cases, and every customer with a cart event is in exactly one.
func TestTheSeedHasTheThreeCasesOfACart(t *testing.T) {
	conn := seeded(t, day)
	// For every customer with a cart event: the purchases before the last
	// one and the purchases after it.
	const carts = `with last as (
			select customer_id, max(occurred_at) as cart from customer_events where type = 'cart_add' group by customer_id
		), counted as (
			select last.customer_id,
				count(p.id) filter (where p.occurred_at < last.cart) as before,
				count(p.id) filter (where p.occurred_at > last.cart) as after
			from last left join customer_events p on p.customer_id = last.customer_id and p.type = 'purchase'
			group by last.customer_id
		) select count(*) from counted where `
	cases := []struct {
		what    string
		where   string
		atLeast int
	}{
		{"bought, then filled the cart again and bought nothing after", "before = 1 and after = 0", 100},
		{"filled the cart and bought afterwards", "before = 0 and after = 1", 150},
		{"filled the cart and bought nothing at all", "before = 0 and after = 0", 300},
	}
	inACase := 0
	for _, c := range cases {
		n := one[int](t, conn, carts+c.where)
		if n < c.atLeast {
			t.Errorf("%d customers %s, want at least %d", n, c.what, c.atLeast)
		}
		inACase += n
	}
	if all := one[int](t, conn, carts+"true"); all != inACase {
		t.Errorf("%d customers have a cart event, but only %d of them are in one of the three cases", all, inACase)
	}
}

// Two seeds that start at the same moment: the second has to wait for the
// first and then find its customers. The test is the Go reviewer's.
func TestASeedWaitsForAnotherSeed(t *testing.T) {
	ctx := context.Background()
	url := testdb.New(t)
	holder, conn := testdb.Connect(t, url), testdb.Connect(t, url)
	if err := store.Migrate(ctx, holder); err != nil {
		t.Fatal(err)
	}
	// The holder is a seed that has written a customer and not committed yet.
	tx, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "lock table customers in exclusive mode"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "insert into customers (id, last_name, birth_date, language, loyalty_tier) values (1, 'Test', '1990-01-01', 'tr', 'silver')"); err != nil {
		t.Fatal(err)
	}
	type result struct {
		did bool
		err error
	}
	got := make(chan result, 1)
	go func() {
		did, err := seed.Run(ctx, conn, day)
		got <- result{did, err}
	}()
	time.Sleep(500 * time.Millisecond) // lets Run reach the lock
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-got; r.err != nil || r.did {
		t.Fatalf("Run = %v, %v, want false and no error", r.did, r.err)
	}
}
