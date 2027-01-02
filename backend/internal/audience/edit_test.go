package audience

import (
	"reflect"
	"slices"
	"strings"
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
	// Nobody has changed the offer, and what was said about it stays.
	offered := r
	offered.Warnings = []Warning{{Kind: OfferMissing, Value: "%20"}, {Kind: OfferInvented, Value: "31 Aralık"}}
	if after, _ := Drop(offered, 1); len(after.Warnings) != 2 {
		t.Errorf("the warnings about the offer without b: %+v", after.Warnings)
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
	// The brief never said who should get it, and that is still to be said.
	r = Reading{Phrases: []Phrase{{Text: "VIP üyelere", Role: RoleOffer, Verdict: Unclear}}, Segment: segment.Segment{Scope: segment.Filtered}}
	if nobody, ok := Drop(r, 0); !ok || nobody.Segment.Scope != segment.Filtered || outcome(nobody) != NoAudience {
		t.Errorf("without an audience: %+v, %v", nobody.Segment, ok)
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
		if got := kinds(carry(before, Reading{Segment: c.after, Offer: c.offer}, "%20 indirim")); !slices.Equal(got, c.want) {
			t.Errorf("%s changed: %v, want %v", what, got, c.want)
		}
	}
	// A last day and a discount without a number were made up as well, and
	// stay so until the offer is another one.
	invented := []Warning{{Kind: OfferInvented, Value: "31 Aralık"}, {Kind: OfferInvented, Value: "ücretsiz kargo"}}
	for want, o := range map[int]Offer{2: {Discount: "ücretsiz kargo", Ends: "31 Aralık"}, 1: {Ends: "31 Aralık"}, 0: {Discount: "%20"}} {
		if got := carry(Reading{Warnings: invented, Offer: Offer{Discount: "ücretsiz kargo", Ends: "31 Aralık"}}, Reading{Offer: o}, "Konya'daki müşterilere"); len(got) != want {
			t.Errorf("with the offer %+v: %+v, want %d of the warnings", o, got, want)
		}
	}
}

// What the model made up stays told while it is in the offer, whatever else a
// person changes, and goes when they changed that.
func TestCarryKeepsWhatWasMadeUp(t *testing.T) {
	const brief = "Konya'daki müşterilere %20 Aralık indirimi ve hediye çeki <brief>"
	offer := func(discount, code, ends string) Offer { return Offer{Discount: discount, Code: code, Ends: ends} }
	const right = "%20 Aralık indirimi"
	for what, c := range map[string]struct {
		model Offer
		edits []Offer
		want  []string
	}{
		"the last day, another discount": {offer(right, "", "31 Aralık"), []Offer{offer("%25", "", "31 Aralık")}, []string{"31 Aralık"}},
		"no last day, its month is left": {offer(right, "", "31 Aralık"), []Offer{offer(right, "", "")}, nil},
		"another last day":               {offer(right, "", "31 Aralık"), []Offer{offer(right, "", "30 Aralık")}, nil},
		"the last day twice":             {offer(right, "", "31 Aralık"), []Offer{offer(right, "", "31 Aralık'a kadar"), offer(right, "", "")}, nil},
		"words, another percentage": {offer("%20 indirim, ücretsiz kargo ve montaj", "", ""),
			[]Offer{offer("%25 indirim, ücretsiz kargo ve montaj", "", ""), offer("%30 indirim, ücretsiz kargo ve montaj", "", "pazar")}, []string{"ücretsiz kargo montaj"}},
		"words, a code is added":           {offer("%20 ve ücretsiz kargo", "", ""), []Offer{offer("%20 ve ücretsiz kargo", "YAZ20", "")}, []string{"ücretsiz kargo"}},
		"what looks like a mark of ours":   {offer(right, "", "<brief>"), []Offer{offer("%25", "", "<brief>")}, []string{"<brief>"}},
		"the last day in other words":      {offer(right, "", "31 Aralık"), []Offer{offer(right, "", "31 Aralık'a kadar")}, nil},
		"the month is made up twice":       {offer("%20 ve Ocak hediyesi", "", "31 Ocak"), []Offer{offer("%20 ve Ocak hediyesi", "", "")}, []string{"Ocak"}},
		"the person adds a word":           {offer("%20 ve ücretsiz kargo", "", ""), []Offer{offer("%20, ücretsiz kargo ve montaj", "", ""), offer("%20, ücretsiz kargoya ek montaj", "", "")}, []string{"ücretsiz kargoya"}},
		"one of the words is left":         {offer("%20, ücretsiz kargo ve montaj", "", ""), []Offer{offer("%20 ve ücretsiz kargo", "", "")}, []string{"ücretsiz kargo"}},
		"the percentage that was missing":  {offer("ücretsiz kargo ve montaj", "", ""), []Offer{offer("%20, ücretsiz kargo ve montaj", "", "")}, []string{"ücretsiz kargo montaj"}},
		"another number of the same":       {offer("%20 ve 12 taksit", "", ""), []Offer{offer("%20 ve 3 taksit", "", "")}, []string{"taksit"}},
		"no words":                         {offer("%20 ve ücretsiz kargo", "", ""), []Offer{offer("%20", "", "")}, nil},
		"a discount of a small word":       {offer("kampanya", "", ""), []Offer{offer("kampanya", "YAZ20", "")}, []string{"kampanya"}},
		"corrected to what the brief says": {offer("hediye kartı", "", ""), []Offer{offer("hediye çeki", "", "")}, nil},
		"a number":                         {offer("%20 ve 12 taksit", "", ""), []Offer{offer("%25 ve 12 taksit", "", "")}, []string{"12 taksit"}},
		"two numbers, and a word is added": {offer("%20, on hediye ve beş çeki", "", ""), []Offer{offer("%20, on hediye, beş çeki ve montaj", "", "")}, []string{"on, beş"}},
		"the second of two words":          {offer("%20, on hediye ve beş yüz çeki", "", ""), []Offer{offer("%20, on hediye, beş yüz çeki ve montaj", "", "")}, []string{"on, beş yüz"}},
		"one of two numbers is left":       {offer("%20, on hediye ve beş çeki", "", ""), []Offer{offer("%20, on hediye", "", "")}, []string{"on"}},
		"a number, and then a part of it":  {offer("%20 ve on beş hediye", "", ""), []Offer{offer("%20 ve on hediye", "", "")}, nil},
		"a percentage in other words":      {offer("%30 indirim", "", ""), []Offer{offer("yüzde 30", "", "")}, []string{"%30"}},
		"another percentage":               {offer("%30 indirim", "", ""), []Offer{offer("%25 indirim", "", "")}, nil},
		"a code that looks like none":      {offer(right, "yaz", ""), []Offer{offer(right, "yaz", "pazar")}, []string{"yaz"}},
	} {
		r := Reading{Offer: c.model}
		for _, w := range aboutOffer(r, asData(brief)) {
			if w.Kind == OfferInvented {
				r.Warnings = append(r.Warnings, w)
			}
		}
		if len(r.Warnings) == 0 {
			t.Errorf("%s: the offer of the model has nothing that is made up", what)
		}
		for _, o := range c.edits {
			after := Reading{Offer: o}
			after.Warnings = carry(r, after, brief)
			r = after
		}
		var got []string
		for _, w := range r.Warnings {
			got = append(got, w.Value)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q is told, want %q", what, got, c.want)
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

// The offer names the gold members, and was in order while the rule had them.
// When a person goes on without them, the offer would go to every tier.
func TestDropAsksAgainAboutPeople(t *testing.T) {
	in := func(id, field, value string) segment.Condition {
		return segment.Condition{ID: id, Type: segment.Attribute, Field: field, Operator: segment.In, Values: []string{value}}
	}
	r := Reading{
		Segment: segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{in("c1", "city", "Konya"), in("c2", "loyalty_tier", "gold")}}},
		Phrases: []Phrase{
			{Text: "Konya'daki", Role: RoleAudience, Verdict: Mapped, ConditionIDs: []string{"c1"}},
			{Text: "gold üyelere", Role: RoleAudience, Verdict: Unclear, ConditionIDs: []string{"c2"}},
			{Text: "gold üyelere %20", Role: RoleOffer, Verdict: Mapped},
			{Text: "Konya'ya özel", Role: RoleTone, Verdict: Mapped},
		},
	}
	after, ok := Drop(r, 1)
	open := Open(after.Phrases, after.Segment)
	if !ok || len(open) != 1 || open[0].Text != "gold üyelere %20" || !strings.Contains(open[0].Note, "teklif sayılmıştı") {
		t.Fatalf("%v, open %+v; want the offer to be asked about", ok, open)
	}
	// And once more without the offer: then nobody is asked again.
	if last, ok := Drop(after, 2); !ok || len(Open(last.Phrases, last.Segment)) != 0 {
		t.Errorf("%v, still open: %+v", ok, Open(last.Phrases, last.Segment))
	}

	// "Gold üyeye özel" may be about the words and not about the people. It
	// said nothing new while the rule had them, and is told now.
	r.Phrases[2].Text = "gold üyeye özel %20"
	after, ok = Drop(r, 1)
	about := func(w Warning) bool { return w.Kind == PeopleElsewhere && w.Value == "gold üyeye özel %20" }
	if !ok || len(Open(after.Phrases, after.Segment)) != 0 || !slices.ContainsFunc(after.Warnings, about) {
		t.Errorf("%v, open %+v, warnings %+v; want the offer to be told", ok, Open(after.Phrases, after.Segment), after.Warnings)
	}

	// The same when the person took the condition out by hand before that.
	byHand := r
	byHand.Segment = segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: r.Segment.Rule.Conditions[:1]}}
	if after, ok = Drop(byHand, 1); !ok || !slices.ContainsFunc(after.Warnings, about) {
		t.Errorf("%v, warnings %+v; want the offer to be told also after an edit", ok, after.Warnings)
	}

	// What was told about a phrase is not told any more when somebody is asked
	// about it, and not when it is gone.
	r.Phrases[2].Text, r.Phrases[3].Text = "gold üyelere %20", "Ankara'ya özel"
	r.Warnings = []Warning{mayNameSomebody(r.Phrases[2]), mayNameSomebody(r.Phrases[3])}
	if after, _ = Drop(r, 1); len(after.Warnings) != 1 || after.Warnings[0].Value != "Ankara'ya özel" {
		t.Errorf("the warnings: %+v, want only the one of the tone", after.Warnings)
	}
}

// A person writes another rule by hand. The offer is for the gold members, and
// the rule takes others too now, or has nobody of them.
func TestAgainLooksAtTheOffer(t *testing.T) {
	tiers := func(values ...string) segment.Segment {
		return segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
			{ID: "c1", Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.In, Values: values}}}}
	}
	first := Reading{Segment: tiers("gold"), Phrases: []Phrase{
		{Text: "gold üyelere", Role: RoleAudience, Verdict: Mapped, ConditionIDs: []string{"c1"}},
		{Text: "gold üyelere %20", Role: RoleOffer, Verdict: Mapped},
		{Text: "gold üyeye özel", Role: RoleTone, Verdict: Mapped},
	}}
	edited := func(r Reading, s segment.Segment) Reading {
		after := r
		after.Segment = s
		return Again(r, after, "")
	}
	for what, s := range map[string]segment.Segment{
		"another tier": tiers("silver"), "one tier more": tiers("gold", "silver"), "everyone": {Scope: segment.Everyone},
	} {
		after := edited(first, s)
		open := slices.DeleteFunc(Open(after.Phrases, after.Segment), func(p Phrase) bool { return p.Role == RoleAudience })
		if len(open) != 1 || open[0].Text != "gold üyelere %20" || !strings.Contains(open[0].Note, "teklif sayılmıştı") {
			t.Errorf("%s: open %+v, want the offer to be asked about", what, open)
		}
		if len(after.Warnings) != 1 || after.Warnings[0].Kind != PeopleElsewhere || after.Warnings[0].Value != "gold üyeye özel" {
			t.Errorf("%s: warnings %+v, want one about the tone", what, after.Warnings)
		}
		if first.Phrases[1].Verdict != Mapped {
			t.Fatalf("%s: the reading of before was changed", what)
		}
		// The same edit sent again tells nothing twice, and with the gold members
		// alone both are in order again.
		if twice := edited(after, s); !reflect.DeepEqual(twice, after) {
			t.Errorf("%s, sent twice:\n%+v\n%+v", what, twice, after)
		}
		if back := edited(after, tiers("gold")); len(Open(back.Phrases, back.Segment)) != 0 || len(back.Warnings) != 0 || back.Phrases[1].Note != "" {
			t.Errorf("%s, and back: %+v, want nothing open and nothing told", what, back)
		}
	}
	// What a person went on without stays so, and what the model could not map
	// is no question of ours.
	dropped := edited(first, tiers("silver"))
	dropped.Phrases[1].Resolution = Dropped
	unclear := first
	unclear.Phrases = clonePhrases(first.Phrases)
	unclear.Phrases[1].Verdict, unclear.Phrases[1].Note = Unclear, "Belli değil."
	if p := edited(dropped, tiers("gold")).Phrases[1]; p.Resolution != Dropped || p.Verdict != Unclear {
		t.Errorf("a phrase that was given up: %+v", p)
	}
	if p := edited(unclear, tiers("gold")).Phrases[1]; p.Verdict != Unclear || p.Note != "Belli değil." {
		t.Errorf("a phrase that the model could not map: %+v", p)
	}
}

// "Herkese %10" was told while the rule had a filter. When a person goes on
// without the only phrase about the audience, the campaign is for everyone.
func TestDropEndsWhatIsTrueNoMore(t *testing.T) {
	r := Reading{Segment: segment.Segment{Scope: segment.Filtered}, Phrases: []Phrase{
		{Text: "podcast dinleyenlere", Role: RoleAudience, Verdict: Unsupported},
		{Text: "herkese %10", Role: RoleOffer, Verdict: Mapped},
	}}
	r.Warnings = r.mayNameOthers()
	if len(r.Warnings) != 1 {
		t.Fatalf("the reading has the warnings %+v, want one", r.Warnings)
	}
	if after, ok := Drop(r, 0); !ok || after.Segment.Scope != segment.Everyone || len(after.Warnings) != 0 {
		t.Errorf("%v, %+v; want everyone, and nothing told", ok, after)
	}
}

// The warning about a cart and no buying names the window. With another one
// it says so, and without the pair it is gone.
func TestTheWarningOfACartFollowsItsWindow(t *testing.T) {
	pair := func(days int) segment.Segment {
		return segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
			{ID: "c1", Type: segment.Event, Event: segment.CartAdd, Operator: segment.Happened, WithinDays: &days},
			{ID: "c2", Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: &days}}}}
	}
	told := []Warning{cartPair(20)}
	if got := carry(Reading{Warnings: told, Segment: pair(20)}, Reading{Segment: pair(90)}, ""); len(got) != 1 || !strings.Contains(got[0].Text, "Son 90 günde") {
		t.Errorf("another window: %+v", got)
	}
	if got := carry(Reading{Warnings: told, Segment: pair(20)}, Reading{Segment: rule("c1")}, ""); len(got) != 0 {
		t.Errorf("no pair: %+v", got)
	}
}
