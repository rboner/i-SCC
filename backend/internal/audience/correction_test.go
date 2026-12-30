package audience

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// What a correction may change, and what it may not. The first answer is
// the one of good with one mistake; the second is right in itself.
func TestWhatACorrectionMayChange(t *testing.T) {
	edit := func(change func(a *answer)) answer {
		a := good(t)
		a.Criteria = clonePhrases(a.Criteria)
		change(&a)
		return a
	}
	misquoted := edit(func(a *answer) { a.Criteria[0].Text = "Konyalı" })
	noIDs := edit(func(a *answer) { a.Criteria[1].ConditionIDs = nil; a.Rule.Conditions = a.Rule.Conditions[:1] })
	nobody := edit(func(a *answer) { a.Criteria = slices.Delete(a.Criteria, 1, 2) })
	openWithID := edit(func(a *answer) { a.Criteria[2].ConditionIDs = []string{"c2"} })
	badWindow := edit(func(a *answer) {
		a.Rule.Conditions[1] = written(t, "filtered", all(strings.Replace(bought, "20", "700", 1))).Rule.Conditions[0]
		a.Criteria[1].ConditionIDs = []string{"c3"}
	})
	withWindow := edit(func(a *answer) {
		a.Rule.Conditions[1] = written(t, "filtered", all(bought)).Rule.Conditions[0]
		a.Criteria[1].ConditionIDs = []string{"c3"}
	})
	for what, c := range map[string]struct {
		first, second answer
		taken         bool
	}{
		"the quotation is right now":     {misquoted, good(t), true},
		"the phrase has its condition":   {noIDs, good(t), true},
		"the condition has its phrase":   {nobody, good(t), true},
		"the open phrase has no id":      {openWithID, good(t), true},
		"the named condition is another": {badWindow, withWindow, true},
		"new ids for the same rule": {misquoted, edit(func(a *answer) {
			a.Rule.Conditions[0].ID, a.Rule.Conditions[1].ID = "x", "y"
			a.Criteria[0].ConditionIDs, a.Criteria[1].ConditionIDs = []string{"x"}, []string{"y"}
		}), true},
		"the condition nobody asked for is gone": {nobody, edit(func(a *answer) {
			a.Criteria = slices.Delete(a.Criteria, 1, 2)
			a.Rule.Conditions = a.Rule.Conditions[:1]
		}), true},

		"the open phrase is mapped now": {misquoted, edit(func(a *answer) { a.Criteria[2].Verdict = Mapped; a.Criteria[2].ConditionIDs = []string{"c2"} }), false},
		"the open phrase is gone":       {misquoted, edit(func(a *answer) { a.Criteria = a.Criteria[:2] }), false},
		"the named open phrase is mapped now": {openWithID, edit(func(a *answer) {
			a.Criteria[2].Verdict = Mapped
			a.Criteria[2].ConditionIDs = []string{"c2"}
		}), false},
		"any for all":     {misquoted, edit(func(a *answer) { a.Rule.Match = "any" }), false},
		"another offer":   {misquoted, edit(func(a *answer) { a.Offer.Code = "YENI20" }), false},
		"another channel": {misquoted, edit(func(a *answer) { a.Channels = []string{"sms"} }), false},
		"another city":    {misquoted, edit(func(a *answer) { a.Rule.Conditions[0].Values = []string{"Bursa"} }), false},
		"a condition more": {misquoted, edit(func(a *answer) {
			a.Rule.Conditions = append(a.Rule.Conditions, written(t, "filtered", all(notSoon)).Rule.Conditions[0])
			a.Criteria[0].ConditionIDs = []string{"c1", "c4"}
		}), false},
		"a phrase more": {misquoted, edit(func(a *answer) {
			a.Criteria = append(a.Criteria, Phrase{Text: "duyuralım", Role: RoleOther, Verdict: Mapped, ConditionIDs: []string{}})
		}), false},
		"another role for a phrase": {misquoted, edit(func(a *answer) {
			a.Criteria[1].Role = RoleTone
			a.Criteria[1].ConditionIDs = []string{}
			a.Criteria[0].ConditionIDs = []string{"c1", "c2"}
		}), false},
		"everyone": {misquoted, edit(func(a *answer) {
			a.Scope, a.Rule = "everyone", nil
			a.Criteria[0].ConditionIDs = []string{EveryoneID}
			a.Criteria[1].Role, a.Criteria[1].ConditionIDs = RoleOther, []string{}
		}), false},
		"the same mistake again": {misquoted, misquoted, false},
	} {
		result, calls, s, err := understand(t, konyaBrief, text(t, c.first), text(t, c.second))
		if err != nil {
			t.Fatal(err)
		}
		if len(calls[0].Codes) == 0 {
			t.Errorf("%s: the first answer has no mistake", what)
		}
		if taken := result.Outcome != Unusable; taken != c.taken {
			t.Errorf("%s: %s, %q; want it taken: %v", what, result.Outcome, result.Problems, c.taken)
		}
		if !c.taken {
			// The first answer is what is shown, with its open phrase.
			if text(t, answer{Criteria: result.Reading.Phrases}) != text(t, answer{Criteria: clonePhrases(c.first.Criteria)}) || len(result.Problems) < 2 && what != "the same mistake again" {
				t.Errorf("%s: what is shown is not the first answer, or nothing says why: %+v", what, result)
			}
		}
		// The model is told its own answer and the exact mistakes.
		_, faults := check(c.first, konyaBrief)
		if q := s.asked[1].User; !strings.Contains(q, Question(konyaBrief)) || !strings.Contains(q, text(t, c.first)) || !strings.Contains(q, faults[0].Message) {
			t.Errorf("%s: the model was asked to correct its answer with %q", what, q)
		}
	}
}

// Three corrections that only one of the comparisons sees: the numbers of
// phrases and of conditions are right in each.
func TestACorrectionThatHidesInItsRoom(t *testing.T) {
	tone := Phrase{Text: "samimi bir dille", Role: RoleTone}
	for what, c := range map[string]struct {
		brief         string
		first, second answer
	}{
		"nobody becomes everyone": {"herkese duyuralım",
			written(t, "filtered", "null", Phrase{Text: "herkesse", Role: RoleOther}),
			written(t, "everyone", "null", p("herkese", EveryoneID))},
		"a condition is exchanged in the room of a missing one": {"Konya'daki silver üyelere",
			written(t, "filtered", all(konya), p("Konyalı", "c1"), p("silver üyelere")),
			written(t, "filtered", all(silver), p("Konya'daki", "c2"), p("silver üyelere", "c2"))},
		"a phrase that nobody named is gone": {"Konya'daki üyelere samimi bir dille",
			written(t, "filtered", all(konya), p("Konyalı", "c1"), tone),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"))},
	} {
		result, _, _, err := understand(t, c.brief, text(t, c.first), text(t, c.second))
		if err != nil || result.Outcome != Unusable {
			t.Errorf("%s: %s, %v; want the correction refused", what, result.Outcome, err)
		}
	}
}

// Two conditions with one id: both are named by the mistake, and both may
// come back with ids of their own.
func TestACorrectionOfTwoConditionsWithOneID(t *testing.T) {
	first := written(t, "filtered", all(konya, strings.Replace(silver, "c2", "c1", 1)), p("Konya'daki", "c1"), p("silver üyelere", "c1"))
	second := written(t, "filtered", all(konya, silver), p("Konya'daki", "c1"), p("silver üyelere", "c2"))
	result, _, _, err := understand(t, "Konya'daki silver üyelere duyuralım.", text(t, first), text(t, second))
	if err != nil || result.Outcome != Ready || len(result.Reading.Segment.Rule.Conditions) != 2 {
		t.Errorf("%+v, %v", result, err)
	}
}

// Two conditions can say the same. A correction is judged the same way every
// time then, and not by the order in which a map happens to be read.
func TestACorrectionIsJudgedTheSameEveryTime(t *testing.T) {
	const twice = "silver üyelere ve gümüş kartlılara duyuralım."
	first := written(t, "filtered", all(silver), p("silver üyelere", "c2"), p("gümüş kartlılara"))
	second := written(t, "filtered", all(silver, strings.Replace(silver, "c2", "c3", 1)), p("silver üyelere", "c2"), p("gümüş kartlılara", "c3"))
	turned := written(t, "filtered", all(strings.Replace(silver, "c2", "c3", 1), silver), p("silver üyelere", "c2"), p("gümüş kartlılara", "c3"))
	_, faults := check(first, twice)
	for range 200 {
		if why := overreach(first, second, faults) + overreach(first, turned, faults); why != "" {
			t.Fatalf("a second condition that says the same as the first: %s", why)
		}
	}
}

// A value that the catalogue does not have is for a person, also when its
// condition has another mistake that is sent back.
func TestAMadeUpValueDoesNotComeBackAsARealOne(t *testing.T) {
	const about = "son 2 yılda bisiklet alanlara"
	condition := func(days, category string) string {
		return all(`{"id":"c1","type":"event","event":"purchase","operator":"happened","within_days":` + days + `,"min_count":null,"category":"` + category + `"}`)
	}
	first := text(t, written(t, "filtered", condition("730", "bisiklet"), p(about, "c1")))
	result, _, _, err := understand(t, about, first, text(t, written(t, "filtered", condition("365", "spor"), p(about, "c1"))))
	if err != nil || result.Outcome != Unusable {
		t.Errorf("bisiklet became spor: %s, %v; want the correction refused", result.Outcome, err)
	}
	// With the window corrected and the value as it was, a person decides,
	// and also when the model says itself that the phrase is unsupported.
	result, _, _, err = understand(t, about, first, text(t, written(t, "filtered", condition("365", "bisiklet"), p(about, "c1"))))
	if err != nil || result.Outcome != NeedsDecision {
		t.Errorf("the value stayed: %s, %q, %v; want a decision of a person", result.Outcome, result.Problems, err)
	}
	result, _, _, err = understand(t, about, first, text(t, written(t, "filtered", "null", Phrase{Text: about, Verdict: Unsupported})))
	if err != nil || result.Outcome != Unusable && result.Outcome != NeedsDecision {
		t.Errorf("the phrase is unsupported now: %s, %v", result.Outcome, err)
	}
}

// Two phrases are misquoted, one of them open. A correction that settles the
// open one and opens the other has as many open phrases as before, and is
// refused: what was honestly unclear stays so, phrase by phrase.
func TestACorrectionMayNotSwapWhatIsOpen(t *testing.T) {
	first := good(t)
	first.Criteria = clonePhrases(first.Criteria)
	first.Criteria[1].Text, first.Criteria[2].Text = "Silver üyelere", "Sadık müşterilere"
	second := good(t)
	second.Criteria = clonePhrases(second.Criteria)
	second.Criteria[1].Verdict, second.Criteria[1].ConditionIDs = Unclear, []string{}
	second.Criteria[2].Verdict, second.Criteria[2].ConditionIDs = Mapped, []string{"c2"}
	if result, _, _, err := understand(t, konyaBrief, text(t, first), text(t, second)); err != nil || result.Outcome != Unusable {
		t.Errorf("the open phrase was swapped: %s, %v; want the correction refused", result.Outcome, err)
	}
	if result, _, _, err := understand(t, konyaBrief, text(t, first), text(t, good(t))); err != nil || result.Outcome != NeedsDecision {
		t.Errorf("both quotations are right now: %s, %q, %v", result.Outcome, result.Problems, err)
	}
}

// An open phrase that points to a condition nobody else asks for: the
// condition may go with the pointer. It may not become another one.
func TestAConditionOnlyAnOpenPhraseAskedFor(t *testing.T) {
	const about = "Sadık müşterilere yazalım."
	first := written(t, "filtered", all(silver), Phrase{Text: "Sadık müşterilere", Verdict: Unclear, ConditionIDs: []string{"c2"}})
	none := written(t, "filtered", "null", Phrase{Text: "Sadık müşterilere", Verdict: Unclear})
	if result, _, _, err := understand(t, about, text(t, first), text(t, none)); err != nil || result.Outcome != NeedsDecision {
		t.Errorf("the condition went: %s, %q, %v; want a decision of a person", result.Outcome, result.Problems, err)
	}
	// A mapped phrase asks for it too: then it stays, also when that phrase
	// was misquoted and may change.
	const both = "Konya'daki silver üyelere ve sadık müşterilere"
	shared := written(t, "filtered", all(konya, silver), p("Konyalı", "c1"), p("silver üyelere", "c2"), Phrase{Text: "sadık müşterilere", Verdict: Unclear, ConditionIDs: []string{"c1"}})
	lost := written(t, "filtered", all(silver), p("Konya'daki", "c2"), p("silver üyelere", "c2"), Phrase{Text: "sadık müşterilere", Verdict: Unclear})
	if result, _, _, err := understand(t, both, text(t, shared), text(t, lost)); err != nil || result.Outcome != Unusable {
		t.Errorf("the city is gone: %s, %v; want the correction refused", result.Outcome, err)
	}
	other := written(t, "filtered", all(konya), Phrase{Text: "Sadık müşterilere", Verdict: Mapped, ConditionIDs: []string{"c1"}})
	if result, _, _, err := understand(t, about, text(t, first), text(t, other)); err != nil || result.Outcome != Unusable {
		t.Errorf("the condition is another one: %s, %v; want the correction refused", result.Outcome, err)
	}
}

// A mistake that names no condition leaves the others as they were: one
// condition without an id is that one, and of too many some may go.
func TestAMistakeOfTheRuleAsAWhole(t *testing.T) {
	const about = "Konya'daki silver üyelere duyuralım."
	noID := text(t, written(t, "filtered", all(konya, strings.Replace(silver, "c2", "", 1)), p("Konya'daki", "c1"), p("silver üyelere", "")))
	fixed := written(t, "filtered", all(konya, silver), p("Konya'daki", "c1"), p("silver üyelere", "c2"))
	bursa := written(t, "filtered", all(strings.Replace(konya, "Konya", "Bursa", 1), silver), p("Konya'daki", "c1"), p("silver üyelere", "c2"))
	if result, _, _, err := understand(t, about, noID, text(t, fixed)); err != nil || result.Outcome != Ready {
		t.Errorf("the condition got its id: %s, %q, %v", result.Outcome, result.Problems, err)
	}
	if result, _, _, err := understand(t, about, noID, text(t, bursa)); err != nil || result.Outcome != Unusable {
		t.Errorf("Konya became Bursa on the way: %s, %v; want the correction refused", result.Outcome, err)
	}

	many := make([]string, segment.MaxConditions+1)
	ids := make([]string, len(many))
	for i := range many {
		ids[i] = fmt.Sprintf("n%d", i)
		many[i] = fmt.Sprintf(`{"id":%q,"type":"number","field":"age","operator":"at_least","value":%d}`, ids[i], 20+i)
	}
	const ages = "20 ile 36 arası"
	tooMany := text(t, written(t, "filtered", all(many...), p(ages, ids...)))
	fewer := written(t, "filtered", all(many[:3]...), p(ages, ids[:3]...))
	if result, _, _, err := understand(t, ages, tooMany, text(t, fewer)); err != nil || result.Outcome != Ready {
		t.Errorf("some of too many conditions went: %s, %q, %v", result.Outcome, result.Problems, err)
	}
	other := written(t, "filtered", all(many[0], strings.Replace(many[1], "21", "60", 1)), p(ages, "n0", "n1"))
	if result, _, _, err := understand(t, ages, tooMany, text(t, other)); err != nil || result.Outcome != Unusable {
		t.Errorf("one of them says something else: %s, %v; want the correction refused", result.Outcome, err)
	}
}
