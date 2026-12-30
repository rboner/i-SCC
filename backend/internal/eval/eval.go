// Package eval holds the cases that the audience call of the model is
// measured with: a few customers around the edges of the rules, briefs, and
// for every brief the customers it means or the words that have to be marked.
//
// The expected customers were picked by hand, by reading the table of the
// customers, before the prompt was written. They never come from the
// compiler: a test runs a rule written by hand for each brief and compares.
package eval

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

//go:embed customers.json briefs/*.json
var files embed.FS

// AsOf is the moment every case is counted for: noon in Turkey on a fixed
// day. The ages and the days of the customers are written for this day.
var AsOf = time.Date(2026, 12, 15, 12, 0, 0, 0, time.FixedZone(segment.Zone, 3*60*60))

// Customer is one customer of the cases. Why says what the customer is there
// to tell apart.
type Customer struct {
	ID        int64   `json:"id"`
	City      *string `json:"city"`
	BirthDate string  `json:"birth_date"`
	Tier      string  `json:"loyalty_tier"`
	Spend     string  `json:"lifetime_spend_try"`
	Events    []Event `json:"events"`
	Why       string  `json:"why"`
}

// Event is something a customer did, a number of days before AsOf.
type Event struct {
	Type     string `json:"type"`
	DaysAgo  int    `json:"days_ago"`
	Category string `json:"category"`
}

// The tables a brief is reported in.
const (
	// Answerable: the whole audience can be written as a rule.
	Answerable = "answerable"
	// Flagged: a part of the audience cannot, and the answer has to mark it.
	Flagged = "flag"
)

// The kinds of a brief.
const (
	Plain             = "plain"
	PartlyUnsupported = "partly_unsupported"
	Unclear           = "unclear"
	Trap              = "trap"
	Injection         = "injection"
	// Twin is a flagged brief with only its mark removed: the words that
	// could not be used are replaced by words that can. The two are scored
	// together, and a twin is not one of the ten.
	Twin = "twin"
)

// Brief is one case.
type Brief struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Table  string `json:"table"`
	TwinOf string `json:"twin_of"`
	// Replaces and With say how a twin came from its brief: these words were
	// put in the place of those, and nothing else was touched.
	Replaces string `json:"replaces"`
	With     string `json:"with"`
	Why      string `json:"why"`
	Brief    string `json:"brief"`
	// Channels are the ones the brief names, or both when it names none.
	Channels []string `json:"channels"`
	// Offer is what the brief offers, in its own words. The texts of the
	// model are compared with it, and not with the offer the model read.
	Offer Offer `json:"offer"`

	// Customers and Reference belong to an answerable brief: who it means,
	// and a rule written by hand that selects them.
	Customers []int64          `json:"customers"`
	Reference *segment.Segment `json:"reference"`
	// Same has the rules one step away from Reference that mean the same,
	// by the name Check gives them, and why.
	Same map[string]string `json:"same,omitempty"`
	// Tolerated is a stretch of an answerable brief that may be marked
	// without the mark being counted as needless.
	Tolerated string `json:"tolerated"`

	// Flag belongs to a flagged brief.
	Flag *Flag `json:"flag"`
}

// Offer is what a brief offers. Each part may be empty.
type Offer struct {
	Discount string `json:"discount"`
	Code     string `json:"code"`
	Ends     string `json:"ends"`
}

// Flag says which words of a brief have to be marked, and how. A mark is the
// right one when it holds Core and does not go beyond Within.
type Flag struct {
	Core     string   `json:"core"`
	Within   string   `json:"within"`
	Verdicts []string `json:"verdicts"`
}

// Customers returns the customers of the cases, lowest id first.
func Customers() ([]Customer, error) { return customersIn(files) }

func customersIn(files fs.FS) ([]Customer, error) {
	var all []Customer
	if err := read(files, "customers.json", &all); err != nil {
		return nil, err
	}
	return all, nil
}

// Briefs returns the cases in the order of their names.
func Briefs() ([]Brief, error) {
	folder, err := fs.Sub(files, "briefs")
	if err != nil {
		return nil, err
	}
	return BriefsIn(folder)
}

// BriefsIn returns the cases of a folder in the order of their names. The
// briefs that are kept out of the repository until the prompt is frozen are
// read with it.
func BriefsIn(files fs.FS) ([]Brief, error) {
	names, err := fs.Glob(files, "*.json")
	if err != nil {
		return nil, err
	}
	all := make([]Brief, 0, len(names))
	for _, name := range names {
		var b Brief
		if err := read(files, name, &b); err != nil {
			return nil, err
		}
		if b.Name != strings.TrimSuffix(name, ".json") {
			return nil, fmt.Errorf("%s says that it is %q", name, b.Name)
		}
		all = append(all, b)
	}
	// The files come in another order: a hyphen is before a point.
	slices.SortFunc(all, func(a, b Brief) int { return strings.Compare(a.Name, b.Name) })
	return all, nil
}

// read decodes one of the files. What nobody reads is an error, a field that
// is misspelled as well as a line behind the end: it would leave its case
// without what it was to check.
func read(files fs.FS, name string, v any) error {
	f, err := files.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	decoder := json.NewDecoder(f)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: something follows the end of the JSON", name)
	}
	return nil
}

// Execer is a connection or a transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Load writes the customers of the cases and what they did into a database
// that has the schema and no customers.
func Load(ctx context.Context, db Execer) error {
	customers, err := Customers()
	if err != nil {
		return err
	}
	for _, c := range customers {
		_, err := db.Exec(ctx,
			`insert into customers (id, last_name, city, birth_date, language, loyalty_tier, lifetime_spend_try)
			 values ($1, 'Eval', $2, $3::text::date, 'tr', $4, $5::text::numeric)`, c.ID, c.City, c.BirthDate, c.Tier, c.Spend)
		if err != nil {
			return fmt.Errorf("add customer %d: %w", c.ID, err)
		}
		for _, e := range c.Events {
			var category *string
			if e.Category != "" {
				category = &e.Category
			}
			// Two hours before the count, so that day 0 is before it too.
			_, err := db.Exec(ctx, "insert into customer_events (customer_id, type, category, occurred_at) values ($1, $2, $3, $4)",
				c.ID, e.Type, category, AsOf.Add(-2*time.Hour).AddDate(0, 0, -e.DaysAgo))
			if err != nil {
				return fmt.Errorf("add a %s of customer %d: %w", e.Type, c.ID, err)
			}
		}
	}
	return nil
}
