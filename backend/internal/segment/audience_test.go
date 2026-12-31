package segment

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// open returns a connection to a migrated database that belongs to this test.
func open(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := testdb.Connect(t, testdb.New(t))
	if err := store.Migrate(context.Background(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return conn
}

type person struct {
	id       int64
	city     any // a string, or nil for no city
	birth    string
	tier     string
	language string
	spend    float64
}

func add(t *testing.T, conn *pgx.Conn, people ...person) {
	t.Helper()
	for _, p := range people {
		if p.birth == "" {
			p.birth = "1990-06-15"
		}
		if p.tier == "" {
			p.tier = "standard"
		}
		if p.language == "" {
			p.language = "tr"
		}
		_, err := conn.Exec(context.Background(),
			"insert into customers (id, last_name, birth_date, language, loyalty_tier, city, lifetime_spend_try) values ($1, 'Test', $2::date, $3, $4, $5, $6)",
			p.id, p.birth, p.language, p.tier, p.city, p.spend)
		if err != nil {
			t.Fatalf("add customer %d: %v", p.id, err)
		}
	}
}

func event(t *testing.T, conn *pgx.Conn, customer int64, kind string, category any, at time.Time) {
	t.Helper()
	_, err := conn.Exec(context.Background(),
		"insert into customer_events (customer_id, type, category, occurred_at) values ($1, $2, $3, $4)",
		customer, kind, category, at)
	if err != nil {
		t.Fatalf("add a %s of customer %d: %v", kind, customer, err)
	}
}

// expect runs a segment and compares who it selects.
func expect(t *testing.T, conn *pgx.Conn, asOf time.Time, what string, s Segment, want ...int64) {
	t.Helper()
	got, err := Audience(context.Background(), conn, s, asOf)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: selected %v, want %v", what, got, want)
	}
}

// "The last 30 days" starts with the first moment of the day, in Turkey, that
// lies 30 days back, and ends at the moment the audience is counted for.
func TestAWindowHasItsThirtiethDayAndNotItsThirtyFirst(t *testing.T) {
	conn := open(t)
	now := noon(t)
	istanbul := now.Location()
	add(t, conn, person{id: 1}, person{id: 2}, person{id: 3}, person{id: 4}, person{id: 5}, person{id: 6})
	event(t, conn, 1, Purchase, nil, now.AddDate(0, 0, -29))
	// The first second of day 30, and the last second of day 31.
	event(t, conn, 2, Purchase, nil, time.Date(2026, 11, 30, 0, 0, 0, 0, istanbul))
	event(t, conn, 3, Purchase, nil, time.Date(2026, 11, 29, 23, 59, 59, 0, istanbul))
	// Customer 4 has bought nothing. Customer 5 buys an hour after the count.
	event(t, conn, 5, Purchase, nil, now.Add(time.Hour))
	// 22:00 UTC on the 29th is one o'clock at night on the 30th in Turkey:
	// day 30 there, day 31 by a UTC calendar.
	event(t, conn, 6, Purchase, nil, time.Date(2026, 11, 29, 22, 0, 0, 0, time.UTC))

	bought := Condition{ID: "c1", Type: Event, Event: Purchase, Operator: Happened, WithinDays: days(30)}
	expect(t, conn, now, "bought in the last 30 days", filtered(All, bought), 1, 2, 6)
	notBought := Condition{ID: "c1", Type: Event, Event: Purchase, Operator: NotHappened, WithinDays: days(30)}
	expect(t, conn, now, "did not buy in the last 30 days", filtered(All, notBought), 3, 4, 5)
	// Without a window the default applies, and it is the same 30 days.
	assumed := Condition{ID: "c1", Type: Event, Event: Purchase, Operator: Happened}
	expect(t, conn, now, "bought, with no window named", filtered(All, assumed), 1, 2, 6)
}

func TestAnEventConditionCountsAndFiltersByCategory(t *testing.T) {
	conn := open(t)
	now := noon(t)
	add(t, conn, person{id: 1}, person{id: 2}, person{id: 3})
	event(t, conn, 1, Purchase, "elektronik", now.AddDate(0, 0, -3))
	event(t, conn, 1, Purchase, "elektronik", now.AddDate(0, 0, -2))
	event(t, conn, 1, Purchase, "giyim", now.AddDate(0, 0, -1))
	event(t, conn, 2, Purchase, "elektronik", now.AddDate(0, 0, -1))
	// A visit is not a purchase.
	event(t, conn, 3, Visit, nil, now.AddDate(0, 0, -1))

	bought := func(min *int, category string) Segment {
		return filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase, Operator: Happened, WithinDays: days(30), MinCount: min, Category: category})
	}
	expect(t, conn, now, "bought", bought(nil, ""), 1, 2)
	expect(t, conn, now, "bought at least twice", bought(count(2), ""), 1)
	expect(t, conn, now, "bought at least three times", bought(count(3), ""), 1)
	expect(t, conn, now, "bought at least four times", bought(count(4), ""))
	expect(t, conn, now, "bought electronics", bought(nil, "elektronik"), 1, 2)
	expect(t, conn, now, "bought electronics at least twice", bought(count(2), "elektronik"), 1)
	expect(t, conn, now, "bought clothes", bought(nil, "giyim"), 1)
	noElectronics := filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase, Operator: NotHappened, WithinDays: days(30), Category: "elektronik"})
	expect(t, conn, now, "bought no electronics", noElectronics, 3)
}

// An abandoned cart: something was added in the window, and nothing was
// bought at or after the last time. The pair "added" and "did not buy" looks
// like it and selects other people.
func TestAnAbandonedCart(t *testing.T) {
	conn := open(t)
	now := noon(t)
	add(t, conn, person{id: 1}, person{id: 2}, person{id: 3}, person{id: 4}, person{id: 5}, person{id: 6}, person{id: 7})
	// 1: bought twenty days ago, filled the cart again ten days ago.
	event(t, conn, 1, Purchase, nil, now.AddDate(0, 0, -20))
	event(t, conn, 1, CartAdd, nil, now.AddDate(0, 0, -10))
	// 2: filled the cart and bought the day after.
	event(t, conn, 2, CartAdd, nil, now.AddDate(0, 0, -12))
	event(t, conn, 2, Purchase, nil, now.AddDate(0, 0, -11))
	// 3: filled the cart and never bought.
	event(t, conn, 3, CartAdd, nil, now.AddDate(0, 0, -5))
	// 4: filled the cart before the window.
	event(t, conn, 4, CartAdd, nil, now.AddDate(0, 0, -40))
	// 5: filled it, bought, and filled it again.
	event(t, conn, 5, CartAdd, nil, now.AddDate(0, 0, -15))
	event(t, conn, 5, Purchase, nil, now.AddDate(0, 0, -14))
	event(t, conn, 5, CartAdd, nil, now.AddDate(0, 0, -3))
	// 6: bought in the very second of the last addition.
	event(t, conn, 6, CartAdd, nil, now.AddDate(0, 0, -3))
	event(t, conn, 6, Purchase, nil, now.AddDate(0, 0, -3))
	// 7: filled the cart, and buys an hour after the count. At the moment of
	// the count the cart is abandoned, and a frozen audience keeps it so.
	event(t, conn, 7, CartAdd, nil, now.AddDate(0, 0, -3))
	event(t, conn, 7, Purchase, nil, now.Add(time.Hour))

	abandoned := filtered(All, Condition{ID: "c1", Type: CartAbandoned, WithinDays: days(30)})
	expect(t, conn, now, "abandoned cart", abandoned, 1, 3, 5, 7)

	pair := filtered(All,
		Condition{ID: "c1", Type: Event, Event: CartAdd, Operator: Happened, WithinDays: days(30)},
		Condition{ID: "c2", Type: Event, Event: Purchase, Operator: NotHappened, WithinDays: days(30)},
	)
	if !HasCartPair(pair.Rule) {
		t.Error("HasCartPair does not see the pair")
	}
	// Customers 1 and 5 have an abandoned cart and are not in the pair.
	expect(t, conn, now, "added and did not buy", pair, 3, 7)
}

func TestACustomerWithoutACityIsInNoListOfCities(t *testing.T) {
	conn := open(t)
	add(t, conn, person{id: 1, city: "İstanbul"}, person{id: 2, city: "Ankara"}, person{id: 3, city: nil})
	in := filtered(All, Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"İstanbul"}})
	expect(t, conn, noon(t), "in İstanbul", in, 1)
	notIn := filtered(All, Condition{ID: "c1", Type: Attribute, Field: "city", Operator: NotIn, Values: []string{"İstanbul"}})
	expect(t, conn, noon(t), "not in İstanbul", notIn, 2)
	either := filtered(Any, in.Rule.Conditions[0], Condition{ID: "c2", Type: Attribute, Field: "city", Operator: NotIn, Values: []string{"İstanbul"}})
	expect(t, conn, noon(t), "in İstanbul or not in İstanbul", either, 1, 2)
}

func TestLanguageAndTierSelectByTheirOwnColumn(t *testing.T) {
	conn := open(t)
	add(t, conn,
		person{id: 1, language: "tr", tier: "gold", city: "Ankara"},
		person{id: 2, language: "en", tier: "silver", city: "Ankara"},
		person{id: 3, language: "en", tier: "gold", city: "İzmir"},
	)
	attribute := func(field, operator string, values ...string) Segment {
		return filtered(All, Condition{ID: "c1", Type: Attribute, Field: field, Operator: operator, Values: values})
	}
	expect(t, conn, noon(t), "English", attribute("language", In, "en"), 2, 3)
	expect(t, conn, noon(t), "not English", attribute("language", NotIn, "en"), 1)
	expect(t, conn, noon(t), "Turkish, by its other name", attribute("language", In, "Türkçe"), 1)
	expect(t, conn, noon(t), "gold", attribute("loyalty_tier", In, "gold"), 1, 3)
	expect(t, conn, noon(t), "not gold", attribute("loyalty_tier", NotIn, "gold"), 2)
	expect(t, conn, noon(t), "in Ankara", attribute("city", In, "Ankara"), 1, 2)
}

// An age is whole years on the day of the count, in Turkey. "At least" and "at
// most" include their bound, "more than" and "less than" do not.
func TestTheBoundsOfAgeAndSpend(t *testing.T) {
	conn := open(t)
	add(t, conn,
		person{id: 1, birth: "1996-12-30", spend: 5000},    // turns 30 on the day of the count
		person{id: 2, birth: "1996-12-31", spend: 4999.99}, // turns 30 the day after
		person{id: 3, birth: "1980-01-01", spend: 5000.01},
	)
	age := func(operator string, years int64) Segment {
		return filtered(All, Condition{ID: "c1", Type: Number, Field: Age, Operator: operator, Value: number(years)})
	}
	expect(t, conn, noon(t), "at least 30", age(AtLeast, 30), 1, 3)
	expect(t, conn, noon(t), "at most 29", age(AtMost, 29), 2)
	expect(t, conn, noon(t), "at most 30", age(AtMost, 30), 1, 2)
	expect(t, conn, noon(t), "older than 29", age(MoreThan, 29), 1, 3)
	expect(t, conn, noon(t), "older than 30", age(MoreThan, 30), 3)
	expect(t, conn, noon(t), "younger than 30", age(LessThan, 30), 2)
	// Half past eleven at night in UTC is the next day in Turkey: customer 2
	// has had the birthday there.
	lateInUTC := time.Date(2026, 12, 30, 23, 30, 0, 0, time.UTC)
	expect(t, conn, lateInUTC, "at least 30, when it is already the 31st in Turkey", age(AtLeast, 30), 1, 2, 3)

	spend := func(operator string, lira int64) Segment {
		return filtered(All, Condition{ID: "c1", Type: Number, Field: LifetimeSpend, Operator: operator, Value: number(lira)})
	}
	expect(t, conn, noon(t), "spent at least 5,000", spend(AtLeast, 5000), 1, 3)
	expect(t, conn, noon(t), "spent at most 5,000", spend(AtMost, 5000), 1, 2)
	// One kuruş more is more. "At least 5,001" would leave customer 3 out.
	expect(t, conn, noon(t), "spent more than 5,000", spend(MoreThan, 5000), 3)
	expect(t, conn, noon(t), "spent at least 5,001", spend(AtLeast, 5001))
	expect(t, conn, noon(t), "spent less than 5,000", spend(LessThan, 5000), 2)
}

func TestAllAnyAndEveryone(t *testing.T) {
	conn := open(t)
	add(t, conn,
		person{id: 1, city: "İstanbul", tier: "gold"},
		person{id: 2, city: "İstanbul", tier: "standard"},
		person{id: 3, city: "Ankara", tier: "gold"},
		person{id: 4, city: "Ankara", tier: "silver"},
	)
	city := Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"İstanbul"}}
	tier := Condition{ID: "c2", Type: Attribute, Field: "loyalty_tier", Operator: In, Values: []string{"gold", "platinum"}}
	expect(t, conn, noon(t), "all", filtered(All, city, tier), 1)
	expect(t, conn, noon(t), "any", filtered(Any, city, tier), 1, 2, 3)
	expect(t, conn, noon(t), "everyone", Segment{Scope: Everyone}, 1, 2, 3, 4)
	// A spelling of the catalogue's value selects the same people.
	spelled := Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"istanbul"}}
	expect(t, conn, noon(t), "all, with istanbul in lower case", filtered(All, spelled, tier), 1)
}

// The ids come lowest first, whatever order the table holds its rows in.
func TestTheAudienceComesInTheOrderOfItsIds(t *testing.T) {
	conn := open(t)
	add(t, conn,
		person{id: 3, city: "Ankara"}, person{id: 1, city: "Ankara"}, person{id: 2, city: "İzmir"},
		person{id: 5, city: "Ankara"}, person{id: 4, city: "Ankara"},
	)
	expect(t, conn, noon(t), "everyone", Segment{Scope: Everyone}, 1, 2, 3, 4, 5)
	ankara := filtered(All, Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"Ankara"}})
	expect(t, conn, noon(t), "in Ankara", ankara, 1, 3, 4, 5)
}

func TestARuleWithAProblemSelectsNobody(t *testing.T) {
	conn := open(t)
	add(t, conn, person{id: 1, city: "İstanbul"})
	unknown := filtered(All, Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"İstanbul'; drop table customers; --"}})
	if ids, err := Audience(context.Background(), conn, unknown, noon(t)); err == nil {
		t.Fatalf("a rule with a value outside the catalogue selected %v", ids)
	}
	expect(t, conn, noon(t), "everyone, afterwards", Segment{Scope: Everyone}, 1)
}

// PostgreSQL's code for "permission denied".
const insufficientPrivilege = "42501"

// The role the audience query runs as can read customers and their events,
// and nothing else: no other table, and no write.
func TestTheReaderRoleCannotWrite(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	add(t, conn, person{id: 1})

	as := func(sql string) error {
		t.Helper()
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, "set local role "+ReaderRole); err != nil {
			t.Fatalf("become %s: %v", ReaderRole, err)
		}
		_, err = tx.Exec(ctx, sql)
		return err
	}
	denied := func(what, sql string) {
		t.Helper()
		err := as(sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != insufficientPrivilege {
			t.Errorf("%s as %s: got %v, want permission denied", what, ReaderRole, err)
		}
	}
	if err := as("select id from customers"); err != nil {
		t.Errorf("read customers as %s: %v", ReaderRole, err)
	}
	if err := as("select id from customer_events"); err != nil {
		t.Errorf("read events as %s: %v", ReaderRole, err)
	}
	denied("add a customer", "insert into customers (id, last_name, birth_date, language, loyalty_tier) values (2, 'Test', '1990-01-01', 'tr', 'standard')")
	denied("change a customer", "update customers set city = 'Ankara'")
	denied("delete the customers", "delete from customers")
	denied("add an event", "insert into customer_events (customer_id, type, occurred_at) values (1, 'purchase', now())")
	denied("read the consent", "select address from channel_consents")
	denied("read the campaigns", "select id from campaigns")
	denied("create a table", "create table loot (id int)")
}

// The audience query itself runs as that role. Seen from outside: when the
// role loses its right to read the customers, the query fails, although the
// connection's own user could still read them.
func TestTheAudienceQueryRunsAsTheReaderRole(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	add(t, conn, person{id: 1})
	if _, err := conn.Exec(ctx, "revoke select on customers from "+ReaderRole); err != nil {
		t.Fatal(err)
	}
	ids, err := Audience(ctx, conn, Segment{Scope: Everyone}, noon(t))
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != insufficientPrivilege {
		t.Fatalf("without the role's right to read customers the query gave %v, %v; want permission denied", ids, err)
	}
	// The connection is still its own user, and that user can read.
	var n int
	if err := conn.QueryRow(ctx, "select count(*) from customers").Scan(&n); err != nil || n != 1 {
		t.Errorf("the connection's own user read %d customers, %v", n, err)
	}
}

// The caller may be in the middle of a transaction, as an approval is. The
// query then runs in a savepoint, sees what the transaction has written, and
// leaves the transaction open and as itself. If the role were not given back,
// the transaction would go on as the read-only role until its commit.
func TestInsideATransactionTheRoleIsGivenBackToo(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	add(t, conn, person{id: 1})
	const another = "insert into customers (id, last_name, birth_date, language, loyalty_tier) values ($1, 'Test', '1990-01-01', 'tr', 'standard')"

	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, another, 2); err != nil {
		t.Fatal(err)
	}
	ids, err := Audience(ctx, tx, Segment{Scope: Everyone}, noon(t))
	if err != nil || !slices.Equal(ids, []int64{1, 2}) {
		t.Fatalf("inside a transaction the query selected %v, %v; want 1 and 2", ids, err)
	}
	var current, session string
	if err := tx.QueryRow(ctx, "select current_user, session_user").Scan(&current, &session); err != nil {
		t.Fatal(err)
	}
	if current != session {
		t.Errorf("after the query the transaction goes on as %s, not as %s", current, session)
	}
	if _, err := tx.Exec(ctx, another, 3); err != nil {
		t.Fatalf("the transaction cannot write after an audience query: %v", err)
	}
	// A segment that is refused leaves the transaction usable as well.
	if _, err := Audience(ctx, tx, Segment{Scope: "some"}, noon(t)); err == nil {
		t.Fatal("a segment with an unknown scope selected someone")
	}
	if _, err := tx.Exec(ctx, another, 4); err != nil {
		t.Fatalf("the transaction cannot write after a refused segment: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("the caller's commit: %v", err)
	}
	expect(t, conn, noon(t), "everyone, after the commit", Segment{Scope: Everyone}, 1, 2, 3, 4)
}

// A caller that runs under a role of its own gets that role back, and not
// the role of the connection.
func TestTheCallersOwnRoleComesBack(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	add(t, conn, person{id: 1})
	// A role belongs to the whole server, so its name carries the name of
	// the database of this test.
	var name string
	if err := conn.QueryRow(ctx, "select 'caller_' || current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	role := pgx.Identifier{name}.Sanitize()
	if _, err := conn.Exec(ctx, "create role "+role+" nologin"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = conn.Exec(context.Background(), "drop role if exists "+role) })

	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "set local role "+role); err != nil {
		t.Fatal(err)
	}
	ids, err := Audience(ctx, tx, Segment{Scope: Everyone}, noon(t))
	if err != nil || !slices.Equal(ids, []int64{1}) {
		t.Fatalf("the query selected %v, %v; want 1", ids, err)
	}
	var current string
	if err := tx.QueryRow(ctx, "select current_user").Scan(&current); err != nil {
		t.Fatal(err)
	}
	if current != name {
		t.Errorf("after the query the caller is %s, not %s as before", current, name)
	}
}

// After an audience query the connection is itself again, so what the caller
// does next is not done as the read-only role.
func TestTheRoleIsGivenBackAfterTheQuery(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	add(t, conn, person{id: 1})
	role := func() (current, session string) {
		t.Helper()
		if err := conn.QueryRow(ctx, "select current_user, session_user").Scan(&current, &session); err != nil {
			t.Fatal(err)
		}
		return current, session
	}
	expect(t, conn, noon(t), "everyone", Segment{Scope: Everyone}, 1)
	if current, session := role(); current != session {
		t.Errorf("after a query the connection is %s, not %s", current, session)
	}
	// Also after a query that fails.
	if _, err := Audience(ctx, conn, Segment{Scope: "some"}, noon(t)); err == nil {
		t.Fatal("a segment with an unknown scope selected someone")
	}
	if current, session := role(); current != session {
		t.Errorf("after a refused segment the connection is %s, not %s", current, session)
	}
	if _, err := conn.Exec(ctx, "insert into customers (id, last_name, birth_date, language, loyalty_tier) values (2, 'Test', '1990-01-01', 'tr', 'standard')"); err != nil {
		t.Errorf("the connection cannot write after an audience query: %v", err)
	}
}
