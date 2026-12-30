package audience

import (
	"slices"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// OutcomeOf says what follows from a reading that was checked before.
func OutcomeOf(r Reading) Outcome { return outcome(r) }

// Edited returns the rule a person wrote in the place of another one, with a
// new id for every condition that took over an id and is another condition:
// of another type, about another field or event, or with another operator.
// The phrase that pointed to the old one has lost its condition then. With
// another value the condition is the same one, corrected.
func Edited(before, after segment.Segment) segment.Segment {
	if before.Rule == nil || after.Rule == nil {
		return after
	}
	old, taken := map[string]segment.Condition{}, map[string]bool{}
	for _, c := range before.Rule.Conditions {
		old[c.ID], taken[c.ID] = c, true
	}
	for _, c := range after.Rule.Conditions {
		taken[c.ID] = true
	}
	out := segment.Rule{Match: after.Rule.Match, Conditions: slices.Clone(after.Rule.Conditions)}
	for i, c := range out.Conditions {
		// Two types have never the same field, event and operator.
		was, known := old[c.ID]
		if !known || was.Field == c.Field && was.Event == c.Event && was.Operator == c.Operator {
			continue
		}
		id := c.ID
		for taken[id] {
			id += "'"
		}
		taken[id] = true
		out.Conditions[i].ID = id
	}
	return segment.Segment{Scope: after.Scope, Rule: &out}
}

// Drop returns a reading without one of its open phrases, or false when the
// phrase waits for no decision. The conditions that only this phrase points
// to go with it, unless it is open because a person took one of them out:
// what they left standing, they kept.
func Drop(r Reading, index int) (Reading, bool) {
	p := r.Phrases[index]
	if len(Open([]Phrase{p}, r.Segment)) == 0 {
		return r, false
	}
	after := r
	after.Phrases = clonePhrases(r.Phrases)
	after.Phrases[index].Resolution = Dropped
	only := func(id string) bool {
		if p.Verdict == Mapped || !slices.Contains(p.ConditionIDs, id) {
			return false
		}
		return !slices.ContainsFunc(after.Phrases, func(q Phrase) bool {
			return q.Role == RoleAudience && q.Resolution != Dropped && slices.Contains(q.ConditionIDs, id)
		})
	}
	after.Segment = without(r.Segment, only)
	if after.Segment.Scope == segment.Filtered && after.Segment.Rule == nil && len(Open(after.Phrases, after.Segment)) == 0 {
		// Nothing is left to filter by, and nobody is asked any more.
		after.Segment = segment.Segment{Scope: segment.Everyone}
	}
	after.Warnings = Carry(r.Warnings, r.Segment, after.Segment, r.Offer)
	return after, true
}

// Carry returns the warnings that are still true after a person has changed
// the rule or the offer. A warning about a condition goes when the condition
// is gone or says something else now: whoever changed it has seen it. The
// others stay, since nobody has answered them.
func Carry(warnings []Warning, before, after segment.Segment, offer Offer) []Warning {
	says := func(s segment.Segment, id string) string {
		for _, c := range contents(s.Rule) {
			if c.id == id {
				return c.says
			}
		}
		return ""
	}
	offered := offerValues(offer)
	out := []Warning{}
	for _, w := range warnings {
		switch {
		case w.ConditionID != "" && (says(after, w.ConditionID) == "" || says(after, w.ConditionID) != says(before, w.ConditionID)):
		case w.Kind == OfferMissing && holds(offered, w.Value):
		case w.Kind == OfferInvented && !holds(offered, w.Value):
		case w.Kind == CartPair && !segment.HasCartPair(after.Rule):
		default:
			out = append(out, w)
		}
	}
	return out
}
