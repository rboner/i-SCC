// Package seed fills an empty database with made-up customers, their consent
// and their events, the same ones every time.
package seed

import (
	"context"
	"fmt"
	"math/big"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/rboner/i-SCC/backend/internal/address"
	"github.com/rboner/i-SCC/backend/internal/catalog"
)

// Customers is how many customers the seed creates.
const Customers = 5000

// EventDays is how far back the events reach from the day of the seed.
const EventDays = 120

// The customers do not depend on the day of the seed: birth dates and the
// dates of consent are counted back from this day. Only the events move.
var fixedDay = time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)

var (
	firstNames = []string{
		"Ayşe", "Fatma", "Emine", "Hatice", "Zeynep", "Elif", "Meryem", "Şerife", "Zehra", "Sultan",
		"Merve", "Büşra", "Esra", "Özlem", "Derya", "Gül", "Selin", "Ceren", "İrem", "Defne",
		"Mehmet", "Mustafa", "Ahmet", "Ali", "Hüseyin", "Hasan", "İbrahim", "İsmail", "Osman", "Yusuf",
		"Murat", "Ömer", "Emre", "Burak", "Can", "Çağrı", "Deniz", "Kerem", "Oğuz", "Ufuk",
	}
	lastNames = []string{
		"Yılmaz", "Kaya", "Demir", "Çelik", "Şahin", "Yıldız", "Yıldırım", "Öztürk", "Aydın", "Özdemir",
		"Arslan", "Doğan", "Kılıç", "Aslan", "Çetin", "Kara", "Koç", "Kurt", "Özkan", "Şimşek",
		"Polat", "Korkmaz", "Erdoğan", "Güneş", "Bulut", "Aksoy", "Tekin", "Uçar", "Güler", "Işık",
	}
	// LongFirstNames are for texts that have to fit a limit with the name
	// filled in.
	LongFirstNames = []string{"Abdurrahman Gazi Muhammed Mustafa", "Fatma Zehra Nurefşan Gülbahar", "Muhammed Abdülkadir Selahattin"}
	longLastNames  = []string{"Karaosmanoğlu Büyükdemirci", "Hacıibrahimoğlu Küçükyılmaz"}

	// How many customers out of a hundred live in each city of the catalogue,
	// in the catalogue's order, and how many have each loyalty tier.
	cityShare = []int{30, 18, 12, 8, 7, 6, 6, 5, 4, 4}
	tierShare = []int{48, 27, 18, 7}
)

// Run fills the database if it has no customer yet and says whether it did.
// now is the day the events are counted back from.
//
// Every run with the same now writes the same rows. The numbers come from a
// generator with a fixed start, and nothing else is random.
func Run(ctx context.Context, conn *pgx.Conn, now time.Time) (seeded bool, err error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin the seed: %w", err)
	}
	// After a commit the rollback does nothing and reports that the
	// transaction is closed. That is expected, so its error is not kept.
	defer func() { _ = tx.Rollback(ctx) }()

	// Two processes that seed at the same moment: the second waits here and
	// then finds customers.
	if _, err := tx.Exec(ctx, "lock table customers in exclusive mode"); err != nil {
		return false, fmt.Errorf("lock customers: %w", err)
	}
	var exists bool
	if err := tx.QueryRow(ctx, "select exists (select from customers)").Scan(&exists); err != nil {
		return false, fmt.Errorf("look for customers: %w", err)
	}
	if exists {
		return false, nil
	}

	data := generate(now)
	copies := []struct {
		table   string
		columns []string
		rows    [][]any
	}{
		{"customers", []string{"id", "first_name", "last_name", "email", "phone", "city", "birth_date", "language", "loyalty_tier", "lifetime_spend_try"}, data.customers},
		{"channel_consents", []string{"channel", "address", "allowed", "changed_at"}, data.consents},
		{"customer_events", []string{"customer_id", "type", "category", "amount_try", "occurred_at"}, data.events},
	}
	for _, c := range copies {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{c.table}, c.columns, pgx.CopyFromRows(c.rows)); err != nil {
			return false, fmt.Errorf("fill %s: %w", c.table, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit the seed: %w", err)
	}
	return true, nil
}

type rows struct {
	customers [][]any
	consents  [][]any
	events    [][]any
}

func generate(now time.Time) rows {
	// A fixed start: the same numbers in the same order on every run. The
	// events have a generator of their own, so that a change to how events
	// are made does not change who the customers are. One column still
	// follows the events: what a customer has spent includes what they paid.
	m := maker{r: rand.New(rand.NewPCG(2026, 1229)), seenPhone: map[string]bool{}}
	eventNumbers := rand.New(rand.NewPCG(2026, 1230))
	now = now.UTC().Truncate(time.Second)
	for id := 1; id <= Customers; id++ {
		// The order is the order of the random numbers: another one makes other
		// customers.
		first, last := m.name()
		city := m.city()
		tierIndex := weightedIndex(m.r, tierShare)
		language := catalog.Languages[0]
		if m.r.IntN(100) < 12 {
			language = catalog.Languages[1]
		}
		birth := fixedDay.AddDate(-(18 + m.r.IntN(58)), 0, -m.r.IntN(365))
		email := m.email(id, first, last)
		phone := m.phone(id)
		var paid int64
		m.out.events, paid = appendEvents(m.out.events, eventNumbers, id, now)
		m.out.customers = append(m.out.customers, []any{
			id, first, last, email, phone, city, birth, language, catalog.LoyaltyTiers[tierIndex], spend(m.r, tierIndex, paid),
		})
	}
	return m.out
}

// maker makes one customer after the other.
type maker struct {
	r             *rand.Rand
	out           rows
	seenPhone     map[string]bool
	previousPhone string
}

// name returns nothing as the first name of some customers.
func (m *maker) name() (first any, last string) {
	first = pick(m.r, firstNames)
	last = pick(m.r, lastNames)
	switch n := m.r.IntN(100); {
	case n < 3:
		first = nil
	case n < 4:
		first = pick(m.r, LongFirstNames)
		last = pick(m.r, longLastNames)
	}
	return first, last
}

// city returns nothing for some customers.
func (m *maker) city() any {
	city := weighted(m.r, catalog.Cities, cityShare)
	if m.r.IntN(100) < 4 {
		return nil
	}
	return city
}

// email makes an address and its consent, or nothing.
func (m *maker) email(id int, first any, last string) any {
	if m.r.IntN(100) >= 95 {
		return nil
	}
	local := "musteri"
	if name, ok := first.(string); ok {
		local = ascii(name) + "." + ascii(last)
	}
	address := mustEmail(fmt.Sprintf("%s%d@example.com", local, id))
	m.out.consents = appendConsent(m.out.consents, m.r, "email", address, 80, 12)
	return address
}

// phone makes a number and its consent, or nothing. About one customer in a
// hundred shares the phone of the customer before.
func (m *maker) phone(id int) any {
	if m.r.IntN(100) >= 95 {
		return nil
	}
	// The id makes the number unique.
	number := mustPhone(fmt.Sprintf("+90 5%02d %07d", 30+m.r.IntN(30), 1000000+id))
	if m.previousPhone != "" && m.r.IntN(100) < 1 {
		number = m.previousPhone
	}
	m.previousPhone = number
	if !m.seenPhone[number] {
		m.seenPhone[number] = true
		m.out.consents = appendConsent(m.out.consents, m.r, "sms", number, 82, 10)
	}
	return number
}

// appendConsent adds the consent row of an address: allowed for allowedShare
// addresses out of a hundred, refused for refusedShare, and no row at all for
// the rest, which also means no consent.
func appendConsent(consents [][]any, r *rand.Rand, channel, addr string, allowedShare, refusedShare int) [][]any {
	n := r.IntN(100)
	if n >= allowedShare+refusedShare {
		return consents
	}
	changed := fixedDay.AddDate(0, 0, -r.IntN(700))
	return append(consents, []any{channel, addr, n < allowedShare, changed})
}

// appendEvents adds what one customer did in the last EventDays days, and
// returns what the customer paid in those days, in kuruş.
//
// Sixteen customers in a hundred belong to one of three groups, built for the
// rule "added to the cart and did not buy". The rule looks at what came after
// the last time something went into the cart. A customer of a group has the
// events of the group and visits, and nothing else: no purchase on a random
// day, which would move the customer into another case. The other customers
// never put anything into the cart.
func appendEvents(events [][]any, r *rand.Rand, id int, now time.Time) ([][]any, int64) {
	var paid int64
	at := func(daysAgo int) time.Time {
		return now.AddDate(0, 0, -daysAgo).Add(-time.Duration(r.IntN(20*3600)) * time.Second)
	}
	add := func(kind string, daysAgo int) {
		var category, amount any
		if kind != "visit" {
			category = pick(r, catalog.Categories)
		}
		if kind == "purchase" {
			cents := int64(5000 + r.IntN(495000))
			paid += cents
			amount = money(cents)
		}
		events = append(events, []any{id, kind, category, amount, at(daysAgo)})
	}

	group := r.IntN(100)
	switch {
	case group < 3: // bought, then filled the cart again and bought nothing after: abandoned
		add("purchase", 20)
		add("cart_add", 10)
	case group < 8: // filled the cart and bought a day later: not abandoned
		add("cart_add", 12)
		add("purchase", 11)
	case group < 16: // filled the cart and bought nothing at all: abandoned
		add("cart_add", 1+r.IntN(29))
	}
	inGroup := group < 16
	for range r.IntN(9) {
		day := 1 + r.IntN(EventDays-1)
		add("visit", day)
		if !inGroup && r.IntN(100) < 25 {
			add("purchase", day)
		}
	}
	return events, paid
}

// spend is what a customer has spent so far: an amount from before the
// events, larger for a higher tier, and on top of it what the customer paid
// in the events. So nobody has spent less than their own purchases add up to.
func spend(r *rand.Rand, tier int, paid int64) pgtype.Numeric {
	low := []int64{0, 300000, 1000000, 3000000}[tier]
	high := []int64{500000, 1500000, 4000000, 15000000}[tier]
	return money(low + r.Int64N(high-low) + paid)
}

// money turns an amount in hundredths of a lira into the exact number the database stores.
func money(cents int64) pgtype.Numeric {
	return pgtype.Numeric{Int: big.NewInt(cents), Exp: -2, Valid: true}
}

func pick(r *rand.Rand, values []string) string { return values[r.IntN(len(values))] }

func weighted(r *rand.Rand, values []string, share []int) string {
	return values[weightedIndex(r, share)]
}

// weightedIndex picks an index; share says how often out of a hundred.
func weightedIndex(r *rand.Rand, share []int) int {
	n := r.IntN(100)
	for i, s := range share {
		if n < s {
			return i
		}
		n -= s
	}
	return len(share) - 1
}

// ascii spells a Turkish name with the letters an e-mail address usually has.
func ascii(name string) string {
	return strings.NewReplacer(
		"ç", "c", "Ç", "c", "ğ", "g", "Ğ", "g", "ı", "i", "I", "i", "İ", "i",
		"ö", "o", "Ö", "o", "ş", "s", "Ş", "s", "ü", "u", "Ü", "u", " ", "",
	).Replace(strings.ToLower(name))
}

// The seed stores addresses the way every other writer has to: through the
// package address. A made-up address that it refuses is a fault in this file.
func mustEmail(raw string) string {
	normal, ok := address.Email(raw)
	if !ok {
		panic("seed: not an e-mail address: " + raw)
	}
	return normal
}

func mustPhone(raw string) string {
	normal, ok := address.Phone(raw)
	if !ok {
		panic("seed: not a phone number: " + raw)
	}
	return normal
}
