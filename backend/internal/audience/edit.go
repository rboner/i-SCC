package audience

import (
	"slices"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// OutcomeOf says what follows from a reading that was checked before.
func OutcomeOf(r Reading) Outcome { return outcome(r) }

// Drop returns a reading without one of its open phrases, or false when the
// phrase waits for no decision. The conditions that only this phrase points
// to go with it.
func Drop(r Reading, index int) (Reading, bool) {
	p := r.Phrases[index]
	if len(Open([]Phrase{p}, r.Segment)) == 0 {
		return r, false
	}
	after := r
	after.Phrases = clonePhrases(r.Phrases)
	after.Phrases[index].Resolution = Dropped
	only := func(id string) bool {
		if !slices.Contains(p.ConditionIDs, id) {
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
