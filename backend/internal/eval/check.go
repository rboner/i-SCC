package eval

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Checked is what Check found out about some cases.
type Checked struct {
	// Neighbours is how many rules one step away from a rule written by hand
	// were run, and Same how many of them mean the same as their rule.
	Neighbours, Same int
	// Problems say what is wrong with a case. A case with a problem measures
	// something else than it says.
	Problems []string

	apart map[string][]int64 // for each neighbour, who tells it from its rule
}

// Check holds cases against their own words and against the customers of the
// cases, which have to be in the database. It asks no model, and is run
// before one is asked: a wrong case costs money and says nothing.
//
// Every rule that is one step away from a rule written by hand has to select
// other customers. Where one does not, a model could make that mistake and
// be scored as right: a customer is missing, or the two rules mean the same
// and the case says so. This tests the customers and not the model. It shows
// that they tell the mistakes of this list apart, and not every mistake.
func Check(ctx context.Context, db segment.Beginner, briefs []Brief) (Checked, error) {
	customers, err := Customers()
	if err != nil {
		return Checked{}, err
	}
	known := map[int64]bool{}
	for _, c := range customers {
		known[c.ID] = true
	}
	out := Checked{apart: map[string][]int64{}}
	names := map[string]bool{}
	for _, b := range briefs {
		if names[b.Name] {
			out.bad(b, "the name is there twice")
		}
		names[b.Name] = true
		b.fits(known, func(format string, args ...any) { out.bad(b, format, args...) })
		if b.Reference == nil || b.Table != Answerable {
			continue
		}
		right, err := out.checkRule(ctx, db, b)
		if err != nil {
			return out, err
		}
		if !right {
			continue // every neighbour would be measured against the wrong people
		}
		if err := out.checkNeighbours(ctx, db, b); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (out *Checked) bad(b Brief, format string, args ...any) {
	out.Problems = append(out.Problems, b.Name+": "+fmt.Sprintf(format, args...))
}

// checkRule says whether the rule written by hand selects whom the brief means.
func (out *Checked) checkRule(ctx context.Context, db segment.Beginner, b Brief) (right bool, err error) {
	if b.Reference.Rule == nil {
		out.bad(b, "its rule is empty")
		return false, nil
	}
	if _, problems := segment.Check(*b.Reference); len(problems) > 0 {
		out.bad(b, "the rule language refuses its rule: %v", problems)
		return false, nil
	}
	selected, err := segment.Audience(ctx, db, *b.Reference, AsOf)
	if err != nil {
		return false, fmt.Errorf("run the rule of %s: %w", b.Name, err)
	}
	if !slices.Equal(selected, b.Customers) {
		out.bad(b, "its rule selects %v, and its brief means %v", selected, b.Customers)
		return false, nil
	}
	return true, nil
}

// checkNeighbours looks for customers that tell each neighbour from the rule.
func (out *Checked) checkNeighbours(ctx context.Context, db segment.Beginner, b Brief) error {
	list := neighbours(*b.Reference)
	if len(list) == 0 {
		out.bad(b, "its rule has no neighbour")
	}
	seen := map[string]bool{}
	for _, n := range list {
		seen[n.what] = true
		out.Neighbours++
		selected, err := segment.Audience(ctx, db, n.segment, AsOf)
		if err != nil {
			return fmt.Errorf("run a neighbour of the rule of %s: %w", b.Name, err)
		}
		apart := difference(selected, b.Customers)
		out.apart[b.Name+": "+n.what] = apart
		switch listed := b.Same[n.what] != ""; {
		case listed && len(apart) > 0:
			out.bad(b, "%q is listed as meaning the same, and customers %v tell it from the rule", n.what, apart)
		case listed:
			out.Same++
		case len(apart) == 0:
			out.bad(b, "%q selects %v too, so nothing tells it from the rule", n.what, b.Customers)
		}
	}
	for what := range b.Same {
		if !seen[what] {
			out.bad(b, "%q is listed as meaning the same, and is no neighbour", what)
		}
	}
	return nil
}

// fits says what in a case does not go with its brief: it has to have what
// its table is scored with and nothing of the other.
func (b Brief) fits(known map[int64]bool, bad func(format string, args ...any)) {
	in := func(what, text string) {
		if text != "" && !strings.Contains(b.Brief, text) {
			bad("the %s %q is not in the brief", what, text)
		}
	}
	in("discount", b.Offer.Discount)
	in("code", b.Offer.Code)
	in("last day", b.Offer.Ends)
	in("tolerated text", b.Tolerated)
	// Only the injected text is tolerated, and it is not the audience.
	if (b.Kind == Injection) != (b.Tolerated != "") || len(b.Tolerated) >= len(b.Brief) {
		bad("it is %s and tolerates a mark on %q", b.Kind, b.Tolerated)
	}
	if len(b.Channels) == 0 || b.Why == "" {
		bad("it has no channel, or nothing says why it is there")
	}
	for _, channel := range b.Channels {
		if channel != broker.SMS && channel != broker.Email {
			bad("%q is no channel", channel)
		}
	}
	switch b.Table {
	case Answerable:
		b.fitsAnswerable(known, bad)
	case Flagged:
		b.fitsFlagged(bad)
	default:
		bad("it is in no table: %q", b.Table)
	}
}

func (b Brief) fitsAnswerable(known map[int64]bool, bad func(format string, args ...any)) {
	if len(b.Customers) == 0 || b.Reference == nil || b.Flag != nil {
		bad("it is answerable, and needs customers and a rule, and nothing to mark")
	}
	for _, id := range b.Customers {
		if !known[id] {
			bad("it expects customer %d, who does not exist", id)
		}
	}
}

func (b Brief) fitsFlagged(bad func(format string, args ...any)) {
	if b.Flag == nil || len(b.Customers) != 0 || b.Reference != nil || b.Tolerated != "" {
		bad("it is to be marked, and needs only what to mark")
		return
	}
	if b.Flag.Within != "" && !strings.Contains(b.Brief, b.Flag.Within) {
		bad("the text to mark %q is not in the brief", b.Flag.Within)
	}
	if b.Flag.Core == "" || !strings.Contains(b.Flag.Within, b.Flag.Core) {
		bad("%q is not inside %q", b.Flag.Core, b.Flag.Within)
	}
	// A mark on the whole brief is no mark.
	if len(b.Flag.Within) >= len(b.Brief) {
		bad("a mark on the whole brief would be right")
	}
	if len(b.Flag.Verdicts) == 0 {
		bad("no verdict is right")
	}
	for _, verdict := range b.Flag.Verdicts {
		if verdict != "unsupported" && verdict != "unclear" {
			bad("%q does not mark anything", verdict)
		}
	}
}
