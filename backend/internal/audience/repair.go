package audience

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// overreach says what a correction changed that it was not asked to change,
// or nothing. Told that one phrase is misquoted, a model can also "correct"
// a phrase it had honestly marked as unclear, and the marketer would never
// hear of it.
//
// A correction may change the conditions and the phrases that a mistake
// names, give a condition to a phrase that had none, and give a phrase to a
// condition that had none. Conditions are compared by what they say and not
// by their ids, which a correction may hand out anew.
func overreach(first, second answer, faults []Fault) string {
	c := correction{
		first: first, second: second,
		before: contents(first.Rule), after: contents(second.Rule),
		conditions: map[string]bool{}, phrases: map[int]bool{},
		optional: map[string]bool{}, gone: map[string]bool{},
	}
	for _, f := range faults {
		c.allow(f)
	}
	for _, look := range []func() string{c.outside, c.theConditions, c.thePhrases, c.theUndecided} {
		if changed := look(); changed != "" {
			return changed
		}
	}
	return ""
}

// correction is a second answer next to the first one.
type correction struct {
	first, second answer
	before, after []content // the conditions of the two

	// What the mistakes allow.
	conditions                map[string]bool // named by a mistake
	phrases                   map[int]bool
	optional                  map[string]bool // conditions that may go, and may not change
	mayGo                     bool            // any condition may go
	newConditions, newPhrases int

	// What became of the conditions nobody named: those that went, and those
	// of the second answer that are not one of them.
	gone map[string]bool
	left []content
}

// allow notes what a mistake lets the correction change.
func (c *correction) allow(f Fault) {
	if f.Condition != "" {
		c.conditions[f.Condition] = true
	}
	if f.Phrase >= 0 {
		c.phrases[f.Phrase] = true
	}
	switch f.Code {
	case needlessID:
		// An open phrase that points to a condition: when it stops, the
		// condition has nobody left who asks for it.
		for _, id := range c.first.Criteria[f.Phrase].ConditionIDs {
			c.optional[id] = !slices.ContainsFunc(c.first.Criteria, func(p Phrase) bool {
				return p.Role == RoleAudience && p.Verdict == Mapped && slices.Contains(p.ConditionIDs, id)
			})
		}
	case noCondition, unknownID:
		c.newConditions++
	case noPhrase, everyonePhrases:
		c.newPhrases++
	case badRule:
		if f.Condition != "" {
			break
		}
		// A mistake that names no condition. Either one has no id, and
		// it is that one. Or there are too many: then some may go, and
		// none may say something else.
		if slices.ContainsFunc(c.before, func(b content) bool { return b.id == "" }) {
			c.conditions[""] = true
		} else {
			c.mayGo = true
		}
	}
}

// outside looks at what is not a condition and not a phrase.
func (c *correction) outside() string {
	first, second := c.first, c.second
	switch {
	case first.Scope != second.Scope:
		return fmt.Sprintf("the scope was %s and is %s", first.Scope, second.Scope)
	case first.Offer != second.Offer:
		return "the offer is another one"
	case !slices.Equal(slices.Sorted(slices.Values(first.Channels)), slices.Sorted(slices.Values(second.Channels))):
		return "the channels are others"
	case first.Rule != nil && second.Rule != nil && first.Rule.Match != second.Rule.Match:
		return fmt.Sprintf("the conditions were joined by %s and are by %s", first.Rule.Match, second.Rule.Match)
	}
	return ""
}

// theConditions: the ones nobody named are all still there. What is left in the
// second rule is new, and there may be one for each that was named and one for
// each phrase that had none. Two conditions can say the same: the one that kept
// its id is taken before another one.
func (c *correction) theConditions() string {
	c.left = slices.Clone(c.after)
	named := 0
	for _, b := range c.before {
		if c.conditions[b.id] {
			named++
			continue
		}
		at := slices.Index(c.left, b)
		if at < 0 {
			at = slices.IndexFunc(c.left, func(d content) bool { return d.says == b.says })
		}
		if at < 0 && (c.mayGo || c.optional[b.id]) {
			c.gone[b.id] = true
			continue
		}
		if at < 0 {
			return fmt.Sprintf("the condition %s is gone or says something else", b.says)
		}
		c.left = slices.Delete(c.left, at, at+1)
	}
	if room := named + c.newConditions; len(c.left) > room {
		return fmt.Sprintf("%d conditions are new, and the mistakes leave room for %d", len(c.left), room)
	}
	return ""
}

// thePhrases: the ones nobody named are all still there, with the same role, the
// same verdict and the same conditions, apart from the conditions that a
// mistake names, that went, or that are new.
func (c *correction) thePhrases() string {
	rest := slices.Clone(c.second.Criteria)
	for i, p := range c.first.Criteria {
		if c.phrases[i] {
			continue
		}
		want := p.says(c.before, func(b content) bool { return c.conditions[b.id] || c.gone[b.id] })
		at := slices.IndexFunc(rest, func(q Phrase) bool {
			return q.says(c.after, func(b content) bool { return slices.Contains(c.left, b) }) == want
		})
		if at < 0 {
			return fmt.Sprintf("the phrase %q is gone or was judged anew", p.Text)
		}
		rest = slices.Delete(rest, at, at+1)
	}
	if room := len(c.phrases) + c.newPhrases; len(rest) > room {
		return fmt.Sprintf("%d phrases are new, and the mistakes leave room for %d", len(rest), room)
	}
	return ""
}

// says is a phrase in one line, to be compared with another: its letters, how
// it was judged, and what its conditions say, apart from the ones to skip.
func (p Phrase) says(all []content, skip func(c content) bool) string {
	var points []string
	for _, c := range all {
		if slices.Contains(p.ConditionIDs, c.id) && !skip(c) {
			points = append(points, c.says)
		}
	}
	slices.Sort(points)
	return strings.Join([]string{string(spell(p.Text).letters), p.Role, p.Verdict, strings.Join(points, ",")}, "|")
}

// theUndecided: a mistake may name an open phrase, for a letter that is missing
// in it, or a condition with a value that the catalogue does not have, for its
// window. Both are for a person to decide about, and still are afterwards, each
// by itself: a phrase that was open must not be settled because another one is
// open now, and a made-up value must not come back as a real one.
func (c *correction) theUndecided() string {
	for _, p := range c.first.Criteria {
		if !undecided(c.first, p) {
			continue
		}
		if q, ok := closest(p, c.second.Criteria); !ok || !undecided(c.second, q) {
			return fmt.Sprintf("the phrase %q was for a person to decide about, and is not any more", p.Text)
		}
	}
	return ""
}

// undecided says whether a phrase is about the audience and for a person to
// decide about: it is open, or it points to a value the catalogue does not
// have.
func undecided(a answer, p Phrase) bool {
	if p.Role != RoleAudience {
		return false
	}
	return p.Verdict != Mapped || a.Rule != nil && slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return len(values(a.Rule, id)) > 0 })
}

// closest returns the phrase of a correction that stands for a phrase of the
// first answer: the one with the most words in common. A phrase that was
// misquoted comes back with other letters, and still with its words. ok is
// false when none has a word in common.
func closest(p Phrase, among []Phrase) (best Phrase, ok bool) {
	most := 0
	for _, q := range among {
		common := 0
		others := strings.Fields(plain(q.Text))
		for _, w := range strings.Fields(plain(p.Text)) {
			if slices.Contains(others, w) {
				common++
			}
		}
		if common > most {
			best, most = q, common
		}
	}
	return best, most > 0
}

// content is one condition: its id, and what it says without the id.
type content struct{ id, says string }

// contents returns the conditions of a rule in their order.
func contents(r *segment.Rule) []content {
	if r == nil {
		return nil
	}
	out := make([]content, len(r.Conditions))
	for i, c := range r.Conditions {
		id := c.ID
		c.ID = ""
		c.Values = slices.Sorted(slices.Values(c.Values))
		encoded, err := json.Marshal(c)
		if err != nil {
			panic(err) // strings and numbers always encode
		}
		out[i] = content{id, string(encoded)}
	}
	return out
}
