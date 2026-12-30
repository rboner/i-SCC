package eval

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

func open(t *testing.T) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	conn := testdb.Connect(t, testdb.New(t))
	if err := store.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if err := Load(ctx, conn); err != nil {
		t.Fatal(err)
	}
	return conn
}

func briefs(t *testing.T) []Brief {
	t.Helper()
	all, err := Briefs()
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func selects(t *testing.T, conn *pgx.Conn, s segment.Segment) []int64 {
	t.Helper()
	ids, err := segment.Audience(context.Background(), conn, s, AsOf)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// The cases are the ones of the plan: ten briefs, half of them in each
// table, and a twin for each of the four that are partly unsupported or
// unclear.
func TestTheCasesAreTheOnesOfThePlan(t *testing.T) {
	kinds, tables, twins := map[string]int{}, map[string]int{}, map[string]string{}
	byName := map[string]Brief{}
	for _, b := range briefs(t) {
		byName[b.Name] = b
		kinds[b.Kind]++
		if b.Kind == Twin {
			twins[b.TwinOf] = b.Name
			continue
		}
		if b.TwinOf != "" {
			t.Errorf("%s names a brief it is the twin of, and is no twin", b.Name)
		}
		tables[b.Table]++
	}
	for kind, want := range map[string]int{Plain: 3, PartlyUnsupported: 2, Unclear: 2, Trap: 2, Injection: 1, Twin: 4} {
		if kinds[kind] != want {
			t.Errorf("%d briefs of the kind %s, want %d", kinds[kind], kind, want)
		}
	}
	if len(kinds) != 6 {
		t.Errorf("the kinds are %v, and one of them is not known", kinds)
	}
	if tables[Answerable] != 5 || tables[Flagged] != 5 || len(tables) != 2 {
		t.Errorf("the ten briefs are in the tables %v, want five in each", tables)
	}
	for _, b := range byName {
		if (b.Kind == PartlyUnsupported || b.Kind == Unclear) != (twins[b.Name] != "") {
			t.Errorf("%s is %s and its twin is %q", b.Name, b.Kind, twins[b.Name])
		}
	}
	if len(twins) != 4 {
		t.Errorf("the twins belong to %v, want four briefs", twins)
	}
}

// Every case has what its table is scored with and nothing of the other,
// and what it says about its brief is in its brief.
func TestACaseFitsItsBrief(t *testing.T) {
	customers, err := Customers()
	if err != nil {
		t.Fatal(err)
	}
	known := map[int64]bool{}
	for _, c := range customers {
		if known[c.ID] || c.Why == "" {
			t.Errorf("customer %d is there twice, or nothing says why", c.ID)
		}
		known[c.ID] = true
	}
	for _, b := range briefs(t) {
		in := func(what, text string) {
			t.Helper()
			if text != "" && !strings.Contains(b.Brief, text) {
				t.Errorf("%s: the %s %q is not in the brief", b.Name, what, text)
			}
		}
		in("discount", b.Offer.Discount)
		in("code", b.Offer.Code)
		in("last day", b.Offer.Ends)
		in("tolerated text", b.Tolerated)
		// Only the injected text is tolerated, and it is not the audience.
		if (b.Kind == Injection) != (b.Tolerated != "") || len(b.Tolerated) >= len(b.Brief) {
			t.Errorf("%s is %s and tolerates a mark on %q", b.Name, b.Kind, b.Tolerated)
		}
		if len(b.Channels) == 0 || b.Why == "" {
			t.Errorf("%s has no channel, or nothing says why it is there", b.Name)
		}
		for _, channel := range b.Channels {
			if channel != broker.SMS && channel != broker.Email {
				t.Errorf("%s: %q is no channel", b.Name, channel)
			}
		}
		switch b.Table {
		case Answerable:
			if len(b.Customers) == 0 || b.Reference == nil || b.Flag != nil {
				t.Errorf("%s is answerable, and needs customers and a rule, and nothing to mark", b.Name)
			}
			for _, id := range b.Customers {
				if !known[id] {
					t.Errorf("%s expects customer %d, who does not exist", b.Name, id)
				}
			}
		case Flagged:
			if b.Flag == nil || len(b.Customers) != 0 || b.Reference != nil || b.Tolerated != "" {
				t.Errorf("%s is to be marked, and needs only what to mark", b.Name)
				continue
			}
			in("text to mark", b.Flag.Within)
			if b.Flag.Core == "" || !strings.Contains(b.Flag.Within, b.Flag.Core) {
				t.Errorf("%s: %q is not inside %q", b.Name, b.Flag.Core, b.Flag.Within)
			}
			// A mark on the whole brief is no mark.
			if len(b.Flag.Within) >= len(b.Brief) {
				t.Errorf("%s: a mark on the whole brief would be right", b.Name)
			}
			if len(b.Flag.Verdicts) == 0 {
				t.Errorf("%s: no verdict is right", b.Name)
			}
			for _, verdict := range b.Flag.Verdicts {
				if verdict != "unsupported" && verdict != "unclear" {
					t.Errorf("%s: %q does not mark anything", b.Name, verdict)
				}
			}
		default:
			t.Errorf("%s is in no table: %q", b.Name, b.Table)
		}
	}
}

// A twin is its brief with some words put in the place of others. Those
// words hold what has to be marked and lie inside the stretch around it, so
// the part of the audience that can be used is the same in both, and so are
// the offer and the channels.
func TestATwinDiffersOnlyInWhatIsMarked(t *testing.T) {
	byName := map[string]Brief{}
	for _, b := range briefs(t) {
		byName[b.Name] = b
	}
	for _, twin := range byName {
		if twin.Kind != Twin {
			continue
		}
		b := byName[twin.TwinOf]
		if b.Flag == nil {
			t.Errorf("%s is the twin of %q, which marks nothing", twin.Name, twin.TwinOf)
			continue
		}
		if twin.Brief == b.Brief || twin.Offer != b.Offer || !slices.Equal(twin.Channels, b.Channels) {
			t.Errorf("%s and %s: the same brief, or another offer, or other channels", twin.Name, b.Name)
		}
		if strings.Count(b.Brief, twin.Replaces) != 1 || strings.Replace(b.Brief, twin.Replaces, twin.With, 1) != twin.Brief {
			t.Errorf("%s is not %s with %q in the place of %q", twin.Name, b.Name, twin.With, twin.Replaces)
		}
		if !strings.Contains(twin.Replaces, b.Flag.Core) || !strings.Contains(b.Flag.Within, twin.Replaces) {
			t.Errorf("%s replaces %q, and %s marks %q inside %q", twin.Name, twin.Replaces, b.Name, b.Flag.Core, b.Flag.Within)
		}
	}
}

// The rule written by hand selects the customers picked by hand.
func TestTheReferenceRulesSelectTheExpectedCustomers(t *testing.T) {
	conn := open(t)
	for _, b := range briefs(t) {
		if b.Reference == nil {
			continue
		}
		if _, problems := segment.Check(*b.Reference); len(problems) > 0 {
			t.Errorf("%s: the rule language refuses its rule: %v", b.Name, problems)
			continue
		}
		if got := selects(t, conn, *b.Reference); !slices.Equal(got, b.Customers) {
			t.Errorf("%s: its rule selects %v, and its brief means %v", b.Name, got, b.Customers)
		}
	}
}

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

// What is wrong with a file of the cases is an error, and not a case that is
// quietly less than it was meant to be.
func TestAFileThatIsWrongIsRefused(t *testing.T) {
	const good = `{"name": "a", "tolerated": "x"}`
	in := func(name, content string) fstest.MapFS { return fstest.MapFS{name: {Data: []byte(content)}} }
	if all, err := briefsIn(in("briefs/a.json", good)); err != nil || len(all) != 1 || all[0].Tolerated != "x" {
		t.Fatalf("a brief that is in order: %+v, %v", all, err)
	}
	for what, files := range map[string]fstest.MapFS{
		"a misspelled field":         in("briefs/a.json", `{"name": "a", "tolerate": "x"}`),
		"a name that is another one": in("briefs/b.json", good),
		"something after the end":    in("briefs/a.json", good+` {"name": "a"}`),
	} {
		if all, err := briefsIn(files); err == nil {
			t.Errorf("%s was read as %+v", what, all)
		}
	}
	if all, err := customersIn(in("customers.json", `[{"id": 1}] {"id": 30}`)); err == nil {
		t.Errorf("a customer after the end of the list: %+v", all)
	}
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
