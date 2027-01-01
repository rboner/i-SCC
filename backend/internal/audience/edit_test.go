package audience

import (
	"slices"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

func rule(ids ...string) segment.Segment {
	var conditions []segment.Condition
	for _, id := range ids {
		conditions = append(conditions, segment.Condition{ID: id, Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{id}})
	}
	return segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: conditions}}
}

func ids(s segment.Segment) []string {
	var out []string
	if s.Rule != nil {
		for _, c := range s.Rule.Conditions {
			out = append(out, c.ID)
		}
	}
	return out
}

// Going on without a phrase takes the conditions along that only this phrase
// asked for. Without anything left to filter by the audience is everyone,
// but not while another phrase is still open.
func TestDrop(t *testing.T) {
	open := func(text string, ids ...string) Phrase {
		return Phrase{Text: text, Role: RoleAudience, Verdict: Unclear, ConditionIDs: ids}
	}
	mapped := func(text string, ids ...string) Phrase {
		return Phrase{Text: text, Role: RoleAudience, Verdict: Mapped, ConditionIDs: ids}
	}
	r := Reading{Phrases: []Phrase{mapped("a", "c1"), open("b", "c2"), open("c", "c1")}, Segment: rule("c1", "c2"),
		Warnings: []Warning{{Kind: AssumedNumber, ConditionID: "c2"}, {Kind: UnusedText, Value: "x"}}}

	if _, ok := Drop(r, 0); ok {
		t.Error("a phrase that waits for nothing was dropped")
	}
	after, ok := Drop(r, 1)
	if !ok || !slices.Equal(ids(after.Segment), []string{"c1"}) || after.Phrases[1].Resolution != Dropped || len(Open(after.Phrases, after.Segment)) != 1 {
		t.Errorf("without b: %+v, %v", after, ok)
	}
	if len(after.Warnings) != 1 || after.Warnings[0].Kind != UnusedText {
		t.Errorf("the warnings without b: %+v, want the one that is about no condition", after.Warnings)
	}
	if r.Phrases[1].Resolution != "" || len(ids(r.Segment)) != 2 {
		t.Errorf("the reading it came from was changed: %+v", r)
	}
	// A condition that a mapped phrase asks for too stays.
	if after, ok := Drop(r, 2); !ok || !slices.Equal(ids(after.Segment), []string{"c1", "c2"}) {
		t.Errorf("without c: %v, %v", ids(after.Segment), ok)
	}
	if _, ok := Drop(after, 1); ok {
		t.Error("a phrase was dropped twice")
	}

	// Two open phrases and no rule: everyone only when both are decided.
	r = Reading{Phrases: []Phrase{open("a"), open("b")}, Segment: segment.Segment{Scope: segment.Filtered}}
	one, _ := Drop(r, 0)
	if one.Segment.Scope != segment.Filtered || outcome(one) != NeedsDecision {
		t.Errorf("with one phrase left to decide: %+v", one.Segment)
	}
	both, _ := Drop(one, 1)
	if both.Segment.Scope != segment.Everyone || both.Segment.Rule != nil || outcome(both) != Ready {
		t.Errorf("with every phrase dropped: %+v", both.Segment)
	}
}

// A warning goes when a person has changed what it is about, and stays when
// they changed something else.
func TestCarry(t *testing.T) {
	cart := func(ids ...string) segment.Segment {
		s := rule(ids...)
		days := 30
		s.Rule.Conditions = append(s.Rule.Conditions,
			segment.Condition{ID: "e1", Type: segment.Event, Event: segment.CartAdd, Operator: segment.Happened, WithinDays: &days},
			segment.Condition{ID: "e2", Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: &days})
		return s
	}
	changed := rule("c1", "c2")
	changed.Rule.Conditions[1].Values = []string{"another"}
	all := []Warning{
		{Kind: AssumedNumber, ConditionID: "c1"}, {Kind: AssumedWindow, ConditionID: "c2"}, {Kind: UnusedText, Value: "x"},
		{Kind: OfferMissing, Value: "%20"}, {Kind: OfferInvented, Value: "KIS20"}, {Kind: CartPair},
	}
	offer := Offer{Code: "KIS20"}
	before := Reading{Warnings: all, Segment: cart("c1", "c2"), Offer: offer}
	for what, c := range map[string]struct {
		after segment.Segment
		offer Offer
		want  []string
	}{
		"nothing":                   {cart("c1", "c2"), offer, []string{AssumedNumber, AssumedWindow, UnusedText, OfferMissing, OfferInvented, CartPair}},
		"a condition is gone":       {cart("c1"), offer, []string{AssumedNumber, UnusedText, OfferMissing, OfferInvented, CartPair}},
		"a condition says another":  {changed, offer, []string{AssumedNumber, UnusedText, OfferMissing, OfferInvented}},
		"the offer has what lacked": {cart("c1", "c2"), Offer{Discount: "%20", Code: "KIS20"}, []string{AssumedNumber, AssumedWindow, UnusedText, OfferInvented, CartPair}},
		"the invented code is gone": {cart("c1", "c2"), Offer{}, []string{AssumedNumber, AssumedWindow, UnusedText, OfferMissing, CartPair}},
	} {
		if got := kinds(Carry(before, Reading{Segment: c.after, Offer: c.offer})); !slices.Equal(got, c.want) {
			t.Errorf("%s changed: %v, want %v", what, got, c.want)
		}
	}
}

// What the model made up stays told while it is in the part of the offer it came
// from, whatever else a person changes.
func TestCarryKeepsWhatWasMadeUp(t *testing.T) {
	day := func(ends string) Offer { return Offer{Discount: "%20 Aralık indirimi", Ends: ends} }
	discount := func(words string) Offer { return Offer{Discount: words, Ends: "31 Aralık"} }
	for what, c := range map[string]struct {
		value         string
		before, after Offer
		stays         bool
	}{
		"the last day, another discount":   {"31 Aralık", day("31 Aralık"), discount("%30"), true},
		"the last day with an ending":      {"31 Aralık", day("31 Aralık"), day("31 ARALIK'a kadar"), true},
		"another last day":                 {"31 Aralık", day("31 Aralık"), day("30 Aralık"), false},
		"no last day":                      {"31 Aralık", day("31 Aralık"), day(""), false},
		"words, another last day":          {"ücretsiz kargo", discount("%20 ve ücretsiz kargo"), Offer{Discount: "%20 ve ücretsiz kargo"}, true},
		"words apart, another last day":    {"ücretsiz montaj", discount("%20, ücretsiz kargo ve montaj"), Offer{Discount: "%20, ücretsiz kargo ve montaj"}, true},
		"words, another percentage":        {"ücretsiz kargo", discount("%20 ve ücretsiz kargo"), discount("%25 ve ücretsiz kargo"), true},
		"no words":                         {"ücretsiz kargo", discount("%20 ve ücretsiz kargo"), discount("%20"), false},
		"all of the discount":              {"kargo bedava", discount("kargo bedava"), Offer{Discount: "kargo bedava"}, true},
		"a discount of a small word":       {"kampanya", discount("kampanya"), Offer{Discount: "kampanya"}, true},
		"corrected to what the brief says": {"hediye kartı", discount("hediye kartı"), discount("hediye çeki"), false},
		"a number":                         {"12", discount("%20 ve 12 taksit"), discount("%25 ve 12 taksit"), true},
		"another number":                   {"12", discount("%20 ve 12 taksit"), discount("%20 ve 3 taksit"), false},
		"a percentage in other words":      {"%30", discount("%30 indirim"), discount("yüzde 30"), true},
		"another percentage":               {"%30", discount("%30 indirim"), discount("%20 indirim"), false},
		"a code that looks like none":      {"yaz", Offer{Discount: "%20 yaz indirimi", Code: "yaz"}, Offer{Discount: "%20 yaz indirimi", Code: "yaz", Ends: "pazar"}, true},
		"no code, its word in the rest":    {"yaz", Offer{Discount: "%20 yaz indirimi", Code: "yaz"}, Offer{Discount: "%20 yaz indirimi"}, false},
	} {
		got := Carry(Reading{Warnings: []Warning{{Kind: OfferInvented, Value: c.value}}, Offer: c.before}, Reading{Offer: c.after})
		if (len(got) == 1) != c.stays {
			t.Errorf("%s: %v, want the warning to stay: %v", what, got, c.stays)
		}
	}
}

// A condition that a person wrote under the id of another one is not the one
// the phrase of the brief asked for. With another value it is.
func TestEdited(t *testing.T) {
	number := int64(30)
	before := rule("c1", "c2", "c3")
	after := rule("c1", "c2", "c4")
	after.Rule.Conditions[0].Values = []string{"another"}
	after.Rule.Conditions[1] = segment.Condition{ID: "c2", Type: segment.Number, Field: segment.Age, Operator: segment.AtLeast, Value: &number}
	if got := ids(Edited(before, after, nil)); !slices.Equal(got, []string{"c1", "c2'", "c4"}) {
		t.Errorf("the ids: %q, want a new one for the condition that is another", got)
	}
	if after.Rule.Conditions[1].ID != "c2" {
		t.Error("the rule it was given was changed")
	}
	turned := rule("c1")
	turned.Rule.Conditions[0].Operator = segment.NotIn
	if got := ids(Edited(rule("c1"), turned, nil)); !slices.Equal(got, []string{"c1'"}) {
		t.Errorf("a condition that was turned around: %q", got)
	}
	language := rule("c1")
	language.Rule.Conditions[0].Field = "language"
	if got := ids(Edited(rule("c1"), language, nil)); !slices.Equal(got, []string{"c1'"}) {
		t.Errorf("another field: %q", got)
	}
	event := func(e string) segment.Segment {
		s := rule("c1")
		s.Rule.Conditions[0] = segment.Condition{ID: "c1", Type: segment.Event, Event: e, Operator: segment.Happened}
		return s
	}
	if got := ids(Edited(event(segment.Visit), event(segment.Purchase), nil)); !slices.Equal(got, []string{"c1'"}) {
		t.Errorf("another event: %q", got)
	}
	if got := ids(Edited(rule("c1", "c1'"), turned, nil)); !slices.Equal(got, []string{"c1''"}) {
		t.Errorf("an id that is taken: %q", got)
	}
	if got := Edited(segment.Segment{Scope: segment.Everyone}, after, nil); !slices.Equal(ids(got), ids(after)) {
		t.Errorf("a rule in the place of none: %q", ids(got))
	}

	// The condition of a phrase is gone. What a person writes under its id
	// is not what the phrase asked for, whatever they write.
	phrases := []Phrase{{Text: "Oradaki", Role: RoleAudience, Verdict: Mapped, ConditionIDs: []string{"c1"}}}
	for what, before := range map[string]segment.Segment{"it was taken out": rule("c2"), "it was replaced before": rule("c1'"), "the scope was everyone": {Scope: segment.Everyone}} {
		if got := ids(Edited(before, rule("c1"), phrases)); slices.Contains(got, "c1") {
			t.Errorf("%s: a new condition has the id %q", what, got)
		}
	}
	if got := ids(Edited(rule("c1"), rule("c1", "c5"), phrases)); !slices.Equal(got, []string{"c1", "c5"}) {
		t.Errorf("one more condition: %q", got)
	}
	// Sent again, the condition keeps the id it got.
	first := Edited(rule("c1"), language, phrases)
	if again := Edited(first, language, phrases); !slices.Equal(ids(again), ids(first)) || slices.Contains(ids(again), "c1") {
		t.Errorf("the same edit twice: %q and then %q", ids(first), ids(again))
	}
	// Also when no phrase names it: a person can have added it.
	first = Edited(rule("c1"), language, nil)
	if again := Edited(first, language, nil); !slices.Equal(ids(again), ids(first)) {
		t.Errorf("the same edit twice, without a phrase: %q and then %q", ids(first), ids(again))
	}
	// Another id is another condition, however alike the two are.
	if got := ids(Edited(rule("c1'"), rule("c2"), nil)); !slices.Equal(got, []string{"c2"}) {
		t.Errorf("a new condition in the place of one like it: %q", got)
	}
	// Of two conditions one is gone, and the other says now what that one said.
	// No phrase names either, and the same edit gives the same ids each time.
	pair := rule("c1", "c2")
	pair.Rule.Conditions[1].Field = "language"
	once := Edited(pair, language, nil)
	if twice := Edited(once, language, nil); !slices.Equal(ids(once), ids(twice)) {
		t.Errorf("the same edit gave %q and then %q", ids(once), ids(twice))
	}
	// Also when the id has a mark already.
	again := rule("c1'")
	again.Rule.Conditions[0].Field = "language"
	once = Edited(rule("c1'"), again, nil)
	if twice := Edited(once, again, nil); !slices.Equal(ids(once), ids(twice)) {
		t.Errorf("the same edit of a marked id gave %q and then %q", ids(once), ids(twice))
	}
	// Not an id that another condition of the new rule has, or a phrase.
	two := rule("c1", "c1'")
	two.Rule.Conditions[0].Field, two.Rule.Conditions[1].Field = "language", "language"
	if got := ids(Edited(first, two, phrases)); !slices.Equal(got, []string{"c1''", "c1'"}) {
		t.Errorf("two conditions alike: %q", got)
	}
	if got := ids(Edited(first, language, append(phrases, Phrase{Text: "podcast", Role: RoleAudience, Verdict: Mapped, ConditionIDs: []string{"c1'"}}))); !slices.Equal(got, []string{"c1''"}) {
		t.Errorf("an id of another phrase: %q", got)
	}
	if got := ids(Edited(rule("c1"), two, nil)); !slices.Equal(got, []string{"c1''", "c1'"}) {
		t.Errorf("an id that the new rule gives to another condition: %q", got)
	}
	// Both are others than before. Each gets an id of its own, and the same one
	// when the edit comes again.
	firstTwo := Edited(rule("c1", "c1'"), two, phrases)
	if got := ids(firstTwo); !slices.Equal(got, []string{"c1''", "c1'''"}) {
		t.Errorf("two conditions that took over an id: %q", got)
	}
	if got := ids(Edited(firstTwo, two, phrases)); !slices.Equal(got, ids(firstTwo)) {
		t.Errorf("the two sent again: %q and then %q", ids(firstTwo), got)
	}
	// The rule has this condition already, under an id that no phrase names. It
	// is the same rule then, and keeps its texts.
	known := language
	known.Rule = &segment.Rule{Match: segment.All, Conditions: slices.Clone(language.Rule.Conditions)}
	known.Rule.Conditions[0].ID = "c5"
	if got := ids(Edited(known, language, phrases)); !slices.Equal(got, []string{"c5"}) {
		t.Errorf("a condition that the rule has under another id: %q", got)
	}
	// The new id is not one that another phrase has lost.
	if got := ids(Edited(segment.Segment{Scope: segment.Everyone}, rule("c1"), append(phrases, Phrase{Text: "podcast", Role: RoleAudience, Verdict: Mapped, ConditionIDs: []string{"c1'"}}))); !slices.Equal(got, []string{"c1''"}) {
		t.Errorf("two phrases without their conditions: %q", got)
	}
}

// A phrase of two conditions, one of which a person took out: going on
// without it leaves the other one, which they kept.
func TestDropKeepsWhatAPersonKept(t *testing.T) {
	p := Phrase{Text: "25-40 yaş arası", Role: RoleAudience, Verdict: Mapped, ConditionIDs: []string{"c1", "c2"}}
	after, ok := Drop(Reading{Phrases: []Phrase{p}, Segment: rule("c1")}, 0)
	if !ok || !slices.Equal(ids(after.Segment), []string{"c1"}) || outcome(after) != Ready {
		t.Errorf("%+v, %v; want the condition that was kept", after, ok)
	}
}
