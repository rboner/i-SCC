package eval

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/catalog"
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
		bad := func(format string, args ...any) {
			out.Problems = append(out.Problems, b.Name+": "+fmt.Sprintf(format, args...))
		}
		if names[b.Name] {
			bad("the name is there twice")
		}
		names[b.Name] = true
		b.fits(known, bad)
		if b.Reference == nil || b.Table != Answerable {
			continue
		}
		if b.Reference.Rule == nil {
			bad("its rule is empty")
			continue
		}
		if _, problems := segment.Check(*b.Reference); len(problems) > 0 {
			bad("the rule language refuses its rule: %v", problems)
			continue
		}
		selected, err := segment.Audience(ctx, db, *b.Reference, AsOf)
		if err != nil {
			return out, fmt.Errorf("run the rule of %s: %w", b.Name, err)
		}
		if !slices.Equal(selected, b.Customers) {
			bad("its rule selects %v, and its brief means %v", selected, b.Customers)
			continue // every neighbour would be measured against the wrong people
		}
		list := neighbours(*b.Reference)
		if len(list) == 0 {
			bad("its rule has no neighbour")
		}
		seen := map[string]bool{}
		for _, n := range list {
			seen[n.what] = true
			out.Neighbours++
			selected, err := segment.Audience(ctx, db, n.segment, AsOf)
			if err != nil {
				return out, fmt.Errorf("run a neighbour of the rule of %s: %w", b.Name, err)
			}
			apart := difference(selected, b.Customers)
			out.apart[b.Name+": "+n.what] = apart
			switch listed := b.Same[n.what] != ""; {
			case listed && len(apart) > 0:
				bad("%q is listed as meaning the same, and customers %v tell it from the rule", n.what, apart)
			case listed:
				out.Same++
			case len(apart) == 0:
				bad("%q selects %v too, so nothing tells it from the rule", n.what, b.Customers)
			}
		}
		for what := range b.Same {
			if !seen[what] {
				bad("%q is listed as meaning the same, and is no neighbour", what)
			}
		}
	}
	return out, nil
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
		if len(b.Customers) == 0 || b.Reference == nil || b.Flag != nil {
			bad("it is answerable, and needs customers and a rule, and nothing to mark")
		}
		for _, id := range b.Customers {
			if !known[id] {
				bad("it expects customer %d, who does not exist", id)
			}
		}
	case Flagged:
		if b.Flag == nil || len(b.Customers) != 0 || b.Reference != nil || b.Tolerated != "" {
			bad("it is to be marked, and needs only what to mark")
			return
		}
		in("text to mark", b.Flag.Within)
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
	default:
		bad("it is in no table: %q", b.Table)
	}
}

// difference returns the ids that are in one of the two lists only.
func difference(a, b []int64) []int64 {
	var apart []int64
	for _, id := range a {
		if !slices.Contains(b, id) {
			apart = append(apart, id)
		}
	}
	for _, id := range b {
		if !slices.Contains(a, id) {
			apart = append(apart, id)
		}
	}
	return apart
}

type neighbour struct {
	what    string
	segment segment.Segment
}

// neighbours returns the rules that are one step away from a rule: a
// condition left out or turned around, a window or a bound moved by one, at
// least for at most, all for any, another value, another event, and for an
// abandoned cart the pair of conditions that looks like one, and the half of
// it that says nothing about buying. Only what the rule language accepts is
// returned.
func neighbours(s segment.Segment) []neighbour {
	var out []neighbour
	add := func(what string, change func(r *segment.Rule)) {
		n := clone(s)
		change(n.Rule)
		if _, problems := segment.Check(n); len(problems) == 0 {
			out = append(out, neighbour{what, n})
		}
	}
	if len(s.Rule.Conditions) > 1 {
		add("the other match", func(r *segment.Rule) {
			r.Match = map[segment.Match]segment.Match{segment.All: segment.Any, segment.Any: segment.All}[r.Match]
		})
	}
	for i, c := range s.Rule.Conditions {
		at := func(what string, change func(c *segment.Condition)) {
			add(c.ID+", "+what, func(r *segment.Rule) { change(&r.Conditions[i]) })
		}
		// The only condition of a rule cannot be left out: that would be
		// everyone, and Check refuses it.
		add(c.ID+", left out", func(r *segment.Rule) { r.Conditions = slices.Delete(r.Conditions, i, i+1) })

		switch c.Type {
		case segment.Attribute:
			at("turned around", func(c *segment.Condition) {
				c.Operator = map[string]string{segment.In: segment.NotIn, segment.NotIn: segment.In}[c.Operator]
			})
			for j, value := range c.Values {
				at("without "+value, func(c *segment.Condition) { c.Values = slices.Delete(c.Values, j, j+1) })
				for _, other := range catalog.Values(c.Field) {
					if !slices.Contains(c.Values, other) {
						at(other+" for "+value, func(c *segment.Condition) { c.Values[j] = other })
					}
				}
			}
		case segment.Number:
			swapped := map[string]string{segment.AtLeast: segment.AtMost, segment.AtMost: segment.AtLeast}[c.Operator]
			at("the other bound", func(c *segment.Condition) { c.Operator = swapped })
			at("turned around", func(c *segment.Condition) {
				value := *c.Value - 1
				if c.Operator == segment.AtMost {
					value = *c.Value + 1
				}
				c.Operator, c.Value = swapped, &value
			})
			for _, step := range []int64{-1, 1} {
				at(fmt.Sprintf("%+d", step), func(c *segment.Condition) { value := *c.Value + step; c.Value = &value })
			}
		case segment.Event:
			at("turned around", func(c *segment.Condition) {
				c.Operator = map[string]string{segment.Happened: segment.NotHappened, segment.NotHappened: segment.Happened}[c.Operator]
				c.MinCount = nil
			})
			for _, event := range []string{segment.Visit, segment.CartAdd, segment.Purchase} {
				if event != c.Event {
					at(event+" for "+c.Event, func(c *segment.Condition) {
						if c.Event = event; event == segment.Visit {
							c.Category = "" // a visit has none
						}
					})
				}
			}
			if c.Operator == segment.Happened {
				count := 1
				if c.MinCount != nil {
					count = *c.MinCount
				}
				for _, step := range []int{-1, 1} {
					at(fmt.Sprintf("count %+d", step), func(c *segment.Condition) { n := count + step; c.MinCount = &n })
				}
			}
			if c.Category != "" {
				at("without its category", func(c *segment.Condition) { c.Category = "" })
				for _, other := range catalog.Categories {
					if other != c.Category {
						at(other+" for "+c.Category, func(c *segment.Condition) { c.Category = other })
					}
				}
			}
		case segment.CartAbandoned:
			at("only the cart", func(c *segment.Condition) {
				*c = segment.Condition{ID: c.ID, Type: segment.Event, Event: segment.CartAdd, Operator: segment.Happened, WithinDays: c.WithinDays}
			})
			add(c.ID+", the pair that looks like it", func(r *segment.Rule) {
				r.Conditions = append(slices.Delete(r.Conditions, i, i+1),
					segment.Condition{ID: "added", Type: segment.Event, Event: segment.CartAdd, Operator: segment.Happened, WithinDays: c.WithinDays},
					segment.Condition{ID: "not bought", Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: c.WithinDays})
			})
		}
		if c.WithinDays != nil {
			for _, step := range []int{-1, 1} {
				at(fmt.Sprintf("window %+d", step), func(c *segment.Condition) { days := *c.WithinDays + step; c.WithinDays = &days })
			}
		}
	}
	return out
}

// clone copies a segment deep enough for one of its conditions to be changed.
func clone(s segment.Segment) segment.Segment {
	r := *s.Rule
	r.Conditions = slices.Clone(r.Conditions)
	for i := range r.Conditions {
		r.Conditions[i].Values = slices.Clone(r.Conditions[i].Values)
	}
	return segment.Segment{Scope: s.Scope, Rule: &r}
}
