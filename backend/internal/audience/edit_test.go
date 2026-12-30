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
		if got := kinds(Carry(all, cart("c1", "c2"), c.after, c.offer)); !slices.Equal(got, c.want) {
			t.Errorf("%s changed: %v, want %v", what, got, c.want)
		}
	}
}
