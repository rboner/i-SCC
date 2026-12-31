package eval

import (
	"fmt"
	"slices"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Every rule that is one step away from a rule written by hand selects other
// customers. Where one does not, a model could make that mistake and be
// scored as right, so either a customer is missing or the two rules mean the
// same, and the list below says why.
//
// This tests the customers, not the model: it shows that they tell the
// mistakes of this list apart, and not that they tell every mistake apart.
func TestEveryNeighbourOfARuleSelectsOthers(t *testing.T) {
	conn := open(t)
	// Neighbours that mean the same as the rule, by name. None so far.
	same := map[string]string{}
	total, seen := 0, map[string]bool{}
	// The customers that are there for something: the ones a brief means,
	// and the ones that alone tell a neighbour from its rule.
	needed := map[int64]bool{}
	for _, b := range briefs(t) {
		if b.Reference == nil {
			continue
		}
		for _, id := range b.Customers {
			needed[id] = true
		}
		list := neighbours(*b.Reference)
		if len(list) == 0 {
			t.Errorf("%s: its rule has no neighbour", b.Name)
		}
		for _, n := range list {
			total++
			name := b.Name + ": " + n.what
			seen[name] = true
			apart := difference(selects(t, conn, n.segment), b.Customers)
			if len(apart) == 1 {
				needed[apart[0]] = true
			}
			if len(apart) == 0 && same[name] == "" {
				t.Errorf("%s: selects %v too, so nothing tells it from the rule", name, b.Customers)
			}
		}
	}
	for name := range same {
		if !seen[name] {
			t.Errorf("%q is listed as meaning the same, and is no neighbour", name)
		}
	}
	customers, err := Customers()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range customers {
		if !needed[c.ID] {
			t.Errorf("customer %d (%s) tells nothing apart that the others do not", c.ID, c.Why)
		}
	}
	t.Logf("%d neighbours, %d of them mean the same as their rule", total, len(same))
	// The exact number, which the README names too: with a limit below it, a
	// kind of step could be lost and nobody would know.
	if total != 136 {
		t.Errorf("%d neighbours were made, want 136: a step was lost or added", total)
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
	n := steps{from: s}
	if len(s.Rule.Conditions) > 1 {
		n.add("the other match", func(r *segment.Rule) {
			r.Match = map[segment.Match]segment.Match{segment.All: segment.Any, segment.Any: segment.All}[r.Match]
		})
	}
	for i, c := range s.Rule.Conditions {
		// The only condition of a rule cannot be left out: that would be
		// everyone, and Check refuses it.
		n.add(c.ID+", left out", func(r *segment.Rule) { r.Conditions = slices.Delete(r.Conditions, i, i+1) })
		at := func(what string, change func(c *segment.Condition)) {
			n.add(c.ID+", "+what, func(r *segment.Rule) { change(&r.Conditions[i]) })
		}
		switch c.Type {
		case segment.Attribute:
			attributeSteps(c, at)
		case segment.Number:
			numberSteps(c, at)
		case segment.Event:
			eventSteps(c, at)
		case segment.CartAbandoned:
			n.cartSteps(i, c)
		}
		if c.WithinDays != nil {
			for _, step := range []int{-1, 1} {
				at(fmt.Sprintf("window %+d", step), func(c *segment.Condition) { days := *c.WithinDays + step; c.WithinDays = &days })
			}
		}
	}
	return n.found
}

// steps collects the neighbours of one rule.
type steps struct {
	from  segment.Segment
	found []neighbour
}

// add makes a neighbour by a change to a copy of the rule.
func (n *steps) add(what string, change func(r *segment.Rule)) {
	s := clone(n.from)
	change(s.Rule)
	if _, problems := segment.Check(s); len(problems) == 0 {
		n.found = append(n.found, neighbour{what, s})
	}
}

// stepper makes a neighbour by a change to one condition.
type stepper func(what string, change func(c *segment.Condition))

func attributeSteps(c segment.Condition, at stepper) {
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
}

func numberSteps(c segment.Condition, at stepper) {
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
}

func eventSteps(c segment.Condition, at stepper) {
	at("turned around", func(c *segment.Condition) {
		c.Operator = map[string]string{segment.Happened: segment.NotHappened, segment.NotHappened: segment.Happened}[c.Operator]
		c.MinCount = nil
	})
	for _, event := range []string{segment.Visit, segment.CartAdd, segment.Purchase} {
		if event != c.Event {
			at(event+" for "+c.Event, func(c *segment.Condition) { c.Event = event })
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
}

func (n *steps) cartSteps(i int, c segment.Condition) {
	added := segment.Condition{ID: c.ID, Type: segment.Event, Event: segment.CartAdd, Operator: segment.Happened, WithinDays: c.WithinDays}
	n.add(c.ID+", only the cart", func(r *segment.Rule) { r.Conditions[i] = added })
	n.add(c.ID+", the pair that looks like it", func(r *segment.Rule) {
		first := added
		first.ID = "added"
		r.Conditions = append(slices.Delete(r.Conditions, i, i+1), first,
			segment.Condition{ID: "not bought", Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: c.WithinDays})
	})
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
