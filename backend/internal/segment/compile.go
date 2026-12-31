package segment

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rboner/i-SCC/backend/internal/catalog"
)

// Zone is the name of the time zone in which "the last N days" and an age
// are counted.
const Zone = "Europe/Istanbul"

// turkey is that zone as a fixed offset. Turkey has been three hours ahead of
// UTC all year since 2016, and a rule looks back a year at most. A fixed
// offset needs no zone data: the image of the binary has none, and a
// missing file would otherwise show only when the first rule runs. A test
// compares the offset with the zone database of the test image.
var turkey = time.FixedZone(Zone, 3*60*60)

// Query is a statement and its arguments. The text is put together from
// fixed pieces only. Whatever a rule holds, a city, a number or a category,
// travels as an argument and never becomes part of the text.
type Query struct {
	SQL  string
	Args []any
}

// Compile returns the query that selects the ids of the customers of a
// segment, as they were at asOf. It checks the segment first and refuses one
// that has a problem, so no caller can run a rule that Check did not pass.
func Compile(s Segment, asOf time.Time) (Query, error) {
	checked, problems := Check(s)
	if len(problems) > 0 {
		parts := make([]string, len(problems))
		for i, p := range problems {
			parts[i] = p.String()
		}
		return Query{}, errors.New("the segment cannot be compiled: " + strings.Join(parts, "; "))
	}
	if checked.Scope == Everyone {
		return Query{SQL: "select c.id from customers c order by c.id"}, nil
	}

	b := &builder{asOf: asOf}
	parts := make([]string, len(checked.Rule.Conditions))
	for i, c := range checked.Rule.Conditions {
		part, err := b.condition(c)
		if err != nil {
			return Query{}, err
		}
		parts[i] = "(" + part + ")"
	}
	joiner := " and "
	if checked.Rule.Match == Any {
		joiner = " or "
	}
	return Query{
		SQL:  "select c.id from customers c where " + strings.Join(parts, joiner) + " order by c.id",
		Args: b.args,
	}, nil
}

// WindowStart returns the first moment of a window of the last days before
// asOf: the start of the day, in Turkey, that lies that many days before the
// day of asOf. The bound is included, so with 30 days an event on the 30th
// day back counts whatever its time, and one on the 31st does not. A whole
// day is used, and not 30 times 24 hours, because the screen shows the window
// to the marketer as a date.
func WindowStart(asOf time.Time, days int) time.Time {
	year, month, day := asOf.In(zone()).Date()
	return time.Date(year, month, day-days, 0, 0, 0, 0, zone())
}

func zone() *time.Location { return turkey }

type builder struct {
	asOf time.Time
	args []any
}

// arg stores a value and returns the placeholder that stands for it.
func (b *builder) arg(value any) string {
	b.args = append(b.args, value)
	return fmt.Sprintf("$%d", len(b.args))
}

func (b *builder) condition(c Condition) (string, error) {
	switch c.Type {
	case Attribute:
		return b.attribute(c)
	case Number:
		return b.number(c)
	case Event:
		return b.event(c), nil
	case CartAbandoned:
		return b.cart(c), nil
	}
	return "", fmt.Errorf("condition %s: no SQL for the type %q", c.ID, c.Type)
}

func (b *builder) attribute(c Condition) (string, error) {
	var column string
	switch c.Field {
	case catalog.City:
		column = "c.city"
	case catalog.Language:
		column = "c.language"
	case catalog.LoyaltyTier:
		column = "c.loyalty_tier"
	default:
		return "", fmt.Errorf("condition %s: no column for the attribute %q", c.ID, c.Field)
	}
	values := b.arg(c.Values)
	if c.Operator == In {
		return column + " = any(" + values + ")", nil
	}
	// A customer without a city is in neither list. SQL would say so by
	// itself, because a comparison with nothing is not true; it is
	// written out so that nobody has to know that.
	return column + " is not null and " + column + " <> all(" + values + ")", nil
}

// comparisons are the operators of a number in SQL. "More than 10,000 lira" is
// not "at least 10,001": somebody has spent 10,000.50.
var comparisons = map[string]string{AtLeast: " >= ", AtMost: " <= ", MoreThan: " > ", LessThan: " < "}

func (b *builder) number(c Condition) (string, error) {
	comparison := comparisons[c.Operator]
	if comparison == "" {
		return "", fmt.Errorf("condition %s: no SQL for the operator %q", c.ID, c.Operator)
	}
	switch c.Field {
	case Age:
		// Whole years on the day of asOf, in Turkey.
		year, month, day := b.asOf.In(zone()).Date()
		today := b.arg(time.Date(year, month, day, 0, 0, 0, 0, time.UTC))
		return "extract(year from age(" + today + "::date, c.birth_date))" + comparison + b.arg(*c.Value), nil
	case LifetimeSpend:
		return "c.lifetime_spend_try" + comparison + b.arg(*c.Value), nil
	}
	return "", fmt.Errorf("condition %s: no column for the number %q", c.ID, c.Field)
}

func (b *builder) event(c Condition) string {
	events := b.events("e", c.Event, *c.WithinDays)
	if c.Category != "" {
		events += " and e.category = " + b.arg(c.Category)
	}
	if c.Operator == NotHappened {
		return "not exists (select 1 from customer_events e where " + events + ")"
	}
	count := 1
	if c.MinCount != nil {
		count = *c.MinCount
	}
	return "(select count(*) from customer_events e where " + events + ") >= " + b.arg(count)
}

// cart is the one definition of an abandoned cart: inside the window something
// was added to the cart, and nothing was bought at or after the last time that
// happened. An older purchase does not count against it, also when it lies
// inside the window.
func (b *builder) cart(c Condition) string {
	return "exists (select 1 from customer_events a where " + b.events("a", CartAdd, *c.WithinDays) +
		" and not exists (select 1 from customer_events p where p.customer_id = c.id" +
		" and p.type = " + b.arg(Purchase) +
		" and p.occurred_at >= a.occurred_at and p.occurred_at <= " + b.arg(b.asOf) + "))"
}

// events returns the part of a where clause that picks the events of one type
// of the customer in the window, for the table alias given.
func (b *builder) events(alias, event string, days int) string {
	return alias + ".customer_id = c.id" +
		" and " + alias + ".type = " + b.arg(event) +
		" and " + alias + ".occurred_at >= " + b.arg(WindowStart(b.asOf, days)) +
		" and " + alias + ".occurred_at <= " + b.arg(b.asOf)
}
