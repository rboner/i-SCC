package eval

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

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

// A report prints the cases as they come: a brief, and then its twin.
func TestTheBriefsAreInTheOrderOfTheirNames(t *testing.T) {
	if all := briefs(t); !slices.IsSortedFunc(all, func(a, b Brief) int { return strings.Compare(a.Name, b.Name) }) {
		t.Error("the briefs are not in the order of their names")
	}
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

// Every case fits its brief, the rule written by hand selects the customers
// picked by hand, and every rule one step away from it selects others.
func TestTheCasesAreInOrder(t *testing.T) {
	conn := open(t)
	all := briefs(t)
	checked, err := Check(context.Background(), conn, all)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range checked.Problems {
		t.Error(p)
	}
	// The exact number, which the README names too: with a limit below it, a
	// kind of step could be lost and nobody would know.
	if checked.Neighbours != 139 || checked.Same != 0 {
		t.Errorf("%d neighbours were made and %d mean the same, want 139 and none: a step was lost or added", checked.Neighbours, checked.Same)
	}

	// The customers that are there for something: the ones a brief means,
	// and the ones that alone tell a neighbour from its rule.
	needed := map[int64]bool{}
	for _, b := range all {
		for _, id := range b.Customers {
			needed[id] = true
		}
	}
	for _, apart := range checked.apart {
		if len(apart) == 1 {
			needed[apart[0]] = true
		}
	}
	customers, err := Customers()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, c := range customers {
		if seen[c.ID] || c.Why == "" {
			t.Errorf("customer %d is there twice, or nothing says why", c.ID)
		}
		seen[c.ID] = true
		if !needed[c.ID] {
			t.Errorf("customer %d (%s) tells nothing apart that the others do not", c.ID, c.Why)
		}
	}
}

// No brief of the repository has a bound that is left out. One that is kept
// apart may, and its neighbours must not get lost without a word.
func TestTheStepsOfABoundThatIsLeftOut(t *testing.T) {
	value := int64(10000)
	for _, operator := range []string{segment.MoreThan, segment.LessThan} {
		c := segment.Condition{ID: "c1", Type: segment.Number, Field: segment.LifetimeSpend, Operator: operator, Value: &value}
		s := segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{c}}}
		// The three other operators, and the value moved by one both ways.
		if got := neighbours(s); len(got) != 5 {
			t.Errorf("%s has %d neighbours, want 5: %+v", operator, len(got), got)
		}
	}
}

// A case that is wrong is found, each for its own reason. The briefs that are
// kept out of the repository go through the same check, and nobody else reads
// them before they are paid for.
func TestAWrongCaseIsFound(t *testing.T) {
	conn := open(t)
	byName := map[string]Brief{}
	for _, b := range briefs(t) {
		byName[b.Name] = b
	}
	for what, c := range map[string]struct {
		of     string
		change func(b *Brief)
		says   string
	}{
		"a discount of another brief":  {"plain-cities", func(b *Brief) { b.Offer.Discount = "%30" }, "is not in the brief"},
		"a code of another brief":      {"plain-cities", func(b *Brief) { b.Offer.Code = "X" }, "is not in the brief"},
		"another last day":             {"plain-cities", func(b *Brief) { b.Offer.Ends = "1 Ocak" }, "is not in the brief"},
		"a tolerated text":             {"plain-cities", func(b *Brief) { b.Tolerated = "İstanbul" }, "tolerates a mark"},
		"an injection without one":     {"injection", func(b *Brief) { b.Tolerated = "" }, "tolerates a mark"},
		"no channel":                   {"plain-cities", func(b *Brief) { b.Channels = nil }, "no channel"},
		"no reason":                    {"plain-cities", func(b *Brief) { b.Why = "" }, "why it is there"},
		"an unknown channel":           {"plain-cities", func(b *Brief) { b.Channels = []string{"push"} }, "is no channel"},
		"no customers":                 {"plain-cities", func(b *Brief) { b.Customers = nil }, "needs customers"},
		"no rule":                      {"plain-cities", func(b *Brief) { b.Reference = nil }, "needs customers and a rule"},
		"an empty rule":                {"plain-cities", func(b *Brief) { b.Reference = &segment.Segment{Scope: segment.Everyone} }, "its rule is empty"},
		"a customer who is not there":  {"plain-cities", func(b *Brief) { b.Customers = []int64{1, 2, 99} }, "does not exist"},
		"other customers":              {"plain-cities", func(b *Brief) { b.Customers = []int64{1, 2} }, "its rule selects [1 2 4]"},
		"a rule that is refused":       {"plain-cities", func(b *Brief) { r := clone(*b.Reference); r.Rule.Conditions[0].Field = "shoe"; b.Reference = &r }, "refuses its rule"},
		"another table":                {"plain-cities", func(b *Brief) { b.Table = "other" }, "in no table"},
		"nothing to mark":              {"unclear-label", func(b *Brief) { b.Flag = nil }, "needs only what to mark"},
		"a mark out of its stretch":    {"unclear-label", func(b *Brief) { f := *b.Flag; f.Core = "Ankara"; b.Flag = &f }, "is not inside"},
		"a mark on everything":         {"unclear-label", func(b *Brief) { f := *b.Flag; f.Within = b.Brief; b.Flag = &f }, "whole brief"},
		"no verdict":                   {"unclear-label", func(b *Brief) { f := *b.Flag; f.Verdicts = nil; b.Flag = &f }, "no verdict"},
		"a verdict that marks nothing": {"unclear-label", func(b *Brief) { f := *b.Flag; f.Verdicts = []string{"mapped"}; b.Flag = &f }, "does not mark"},
		"a stretch that is not there":  {"unclear-label", func(b *Brief) { f := *b.Flag; f.Within = "VIP kişileri"; b.Flag = &f }, "is not in the brief"},
		"the same, and it is not":      {"plain-cities", func(b *Brief) { b.Same = map[string]string{"c1, turned around": "x"} }, "tell it from the rule"},
		"the same, and no neighbour":   {"plain-cities", func(b *Brief) { b.Same = map[string]string{"c9": "x"} }, "is no neighbour"},
		// Nobody in the customers put cosmetics into a cart, so one more day
		// for this condition cannot be told apart.
		"a rule with a blind spot": {"plain-cities", func(b *Brief) {
			r := clone(*b.Reference)
			days := 200
			r.Rule.Conditions = append(r.Rule.Conditions, segment.Condition{ID: "c2", Type: segment.Event, Event: segment.CartAdd, Category: "kozmetik", Operator: segment.NotHappened, WithinDays: &days})
			b.Reference = &r
		}, "nothing tells it from the rule"},
	} {
		b := byName[c.of]
		c.change(&b)
		checked, err := Check(context.Background(), conn, []Brief{b})
		if err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		if !strings.Contains(strings.Join(checked.Problems, "\n"), c.says) {
			t.Errorf("%s: the problems are %q, want one with %q", what, checked.Problems, c.says)
		}
	}
	twice := byName["plain-cities"]
	if checked, err := Check(context.Background(), conn, []Brief{twice, twice}); err != nil || len(checked.Problems) != 1 {
		t.Errorf("a brief that is there twice: %+v, %v", checked, err)
	}
	// One that means the same is counted, and is no problem.
	blind := byName["plain-cities"]
	blind.Same = map[string]string{}
	r := clone(*blind.Reference)
	days := 200
	r.Rule.Conditions = append(r.Rule.Conditions, segment.Condition{ID: "c2", Type: segment.Event, Event: segment.CartAdd, Category: "kozmetik", Operator: segment.NotHappened, WithinDays: &days})
	blind.Reference = &r
	checked, err := Check(context.Background(), conn, []Brief{blind})
	if err != nil || len(checked.Problems) == 0 {
		t.Fatalf("the blind spot: %+v, %v", checked, err)
	}
	for name, apart := range checked.apart {
		if len(apart) == 0 {
			blind.Same[strings.TrimPrefix(name, blind.Name+": ")] = "nobody here put cosmetics into a cart"
		}
	}
	if checked, err = Check(context.Background(), conn, []Brief{blind}); err != nil || len(checked.Problems) != 0 || checked.Same != len(blind.Same) {
		t.Errorf("with its neighbours listed: %+v, %v", checked, err)
	}
}

// What is wrong with a file of the cases is an error, and not a case that is
// quietly less than it was meant to be.
func TestAFileThatIsWrongIsRefused(t *testing.T) {
	const good = `{"name": "a", "tolerated": "x"}`
	in := func(name, content string) fstest.MapFS { return fstest.MapFS{name: {Data: []byte(content)}} }
	if all, err := BriefsIn(in("a.json", good)); err != nil || len(all) != 1 || all[0].Tolerated != "x" {
		t.Fatalf("a brief that is in order: %+v, %v", all, err)
	}
	for what, files := range map[string]fstest.MapFS{
		"a misspelled field":         in("a.json", `{"name": "a", "tolerate": "x"}`),
		"a name that is another one": in("b.json", good),
		"something after the end":    in("a.json", good+` {"name": "a"}`),
	} {
		if all, err := BriefsIn(files); err == nil {
			t.Errorf("%s was read as %+v", what, all)
		}
	}
	if all, err := customersIn(in("customers.json", `[{"id": 1}] {"id": 30}`)); err == nil {
		t.Errorf("a customer after the end of the list: %+v", all)
	}
}
