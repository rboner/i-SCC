package eval

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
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
