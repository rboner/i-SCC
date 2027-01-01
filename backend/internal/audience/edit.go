package audience

import (
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// OutcomeOf says what follows from a reading that was checked before.
func OutcomeOf(r Reading) Outcome { return outcome(r) }

// Edited returns the rule a person wrote in the place of another one, with a
// new id for every condition whose id is taken by another condition: one
// about another field or event or with another operator, or one that is gone
// and that a phrase of the brief still names. Such a phrase has lost its
// condition, and must not get another one that happens to have the same id.
// With another value the condition is the same one, corrected. The same edit
// sent again gives the same ids: with others the rule would be another one,
// and its texts would be gone.
func Edited(before, after segment.Segment, phrases []Phrase) segment.Segment {
	if after.Rule == nil {
		return after
	}
	old, taken, named := map[string]segment.Condition{}, map[string]bool{}, map[string]bool{}
	if before.Rule != nil {
		for _, c := range before.Rule.Conditions {
			old[c.ID], taken[c.ID] = c, true
		}
	}
	for _, p := range phrases {
		for _, id := range p.ConditionIDs {
			named[id], taken[id] = true, true
		}
	}
	for _, c := range after.Rule.Conditions {
		taken[c.ID] = true
	}
	out := segment.Rule{Match: after.Rule.Match, Conditions: slices.Clone(after.Rule.Conditions)}
	// Two types have never the same field, event and operator.
	same := func(a, b segment.Condition) bool {
		return a.Field == b.Field && a.Event == b.Event && a.Operator == b.Operator
	}
	used := map[string]bool{} // by the rule that is written
	for _, c := range after.Rule.Conditions {
		used[c.ID] = true
	}
	for i, c := range out.Conditions {
		was, known := old[c.ID]
		if known && same(was, c) {
			continue
		}
		free := !known && !named[c.ID]
		id, again := c.ID, false
		if before.Rule != nil {
			// The id this condition got the last time it was sent: its own
			// with a mark behind it. The id of a condition like it does only
			// when a phrase names its own, for then it does so every time.
			at := slices.IndexFunc(before.Rule.Conditions, func(b segment.Condition) bool {
				return same(b, c) && !used[b.ID] && !named[b.ID] && (named[c.ID] || marked(b.ID, c.ID))
			})
			if at >= 0 {
				id, again = before.Rule.Conditions[at].ID, true
				taken[id] = false
			}
		}
		if free && !again {
			continue
		}
		for taken[id] {
			id += "'"
		}
		taken[id], used[id] = true, true
		out.Conditions[i].ID = id
	}
	return segment.Segment{Scope: after.Scope, Rule: &out}
}

// marked says whether an id is another one with marks behind it, as Edited gives
// them: "c1'" and "c1”" are "c1" with marks, and "c1”" is "c1'" with one.
func marked(id, of string) bool {
	marks, begins := strings.CutPrefix(id, of)
	return begins && strings.Trim(marks, "'") == ""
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
	told := after.askAgain(r)
	if after.Segment.Scope == segment.Filtered && after.Segment.Rule == nil && len(Open(after.Phrases, after.Segment)) == 0 &&
		slices.ContainsFunc(after.Phrases, func(q Phrase) bool { return q.Role == RoleAudience }) {
		// Nothing is left to filter by, and nobody is asked any more. A brief
		// that never named an audience still has to be given one.
		after.Segment = segment.Segment{Scope: segment.Everyone}
	}
	// What was said about a phrase goes with the phrase, and when somebody is
	// asked about it instead. The offer is the same, so Carry needs no brief.
	after.Warnings = slices.DeleteFunc(Carry(r, after, ""), func(w Warning) bool {
		return w.Kind == PeopleElsewhere && !slices.ContainsFunc(after.Phrases, func(q Phrase) bool {
			return q.Text == w.Value && q.Resolution != Dropped && !notMapped(q)
		})
	})
	after.Warnings = append(after.Warnings, told...)
	return after, true
}

// askAgain looks at the phrases that are not about the audience once more, after
// the rule has lost a condition. "Gold üyelere %20" was in order as an offer
// while the rule had the gold members. Now it goes to more people, and somebody
// is asked, or is told when the phrase only may name them.
func (r *Reading) askAgain(before Reading) (told []Warning) {
	for i, p := range r.Phrases {
		if p.Resolution == Dropped {
			continue
		}
		switch now := peopleIn(*r, p); {
		case now == certainly:
			r.Phrases[i].Verdict, r.Phrases[i].Note = Unclear, saysWho(p, r.Offer)
		case now == perhaps && !slices.ContainsFunc(before.Warnings, func(w Warning) bool { return w.Kind == PeopleElsewhere && w.Value == p.Text }):
			told = append(told, mayNameSomebody(p))
		}
	}
	return told
}

// Carry returns the warnings of a reading that are still true after a person has
// changed its rule or its offer. A warning about a condition goes when the
// condition is gone or says something else now: whoever changed it has seen it.
// The others stay, since nobody has answered them.
func Carry(before, after Reading, brief string) []Warning {
	says := func(s segment.Segment, id string) string {
		for _, c := range contents(s.Rule) {
			if c.id == id {
				return c.says
			}
		}
		return ""
	}
	out := []Warning{}
	for _, w := range before.Warnings {
		switch {
		case w.ConditionID != "" && (says(after.Segment, w.ConditionID) == "" || says(after.Segment, w.ConditionID) != says(before.Segment, w.ConditionID)):
		case w.Kind == CartPair:
			// It names the window, which may be another one now.
			if days := segment.CartPairDays(after.Segment.Rule); days > 0 {
				out = append(out, cartPair(days))
			}
		case before.Offer != after.Offer && (w.Kind == OfferMissing || w.Kind == OfferInvented):
			out = append(out, stillWrong(w, before.Offer, after, asData(brief))...)
		default:
			out = append(out, w)
		}
	}
	return out
}

// stillWrong returns what is left of a warning about an offer now that there is
// another offer, which is held against the brief again. Of several words that were
// made up some may be left. What the person wrote is no news to them, and not told.
func stillWrong(w Warning, was Offer, now Reading, brief string) []Warning {
	if slices.ContainsFunc(aboutOffer(now, brief), func(n Warning) bool { return n.Value == w.Value }) {
		return []Warning{w}
	}
	if w.Kind == OfferMissing || w.Value == was.Ends {
		return nil
	}
	words := slices.DeleteFunc(added(now.Offer.Discount, aboutNobody(now, brief)), func(word string) bool {
		return len(added(word, w.Value)) > 0
	})
	if len(words) == 0 {
		return nil
	}
	return []Warning{madeUp(strings.Join(words, " "))}
}
