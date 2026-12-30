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
	namedConditions, namedPhrases := map[string]bool{}, map[int]bool{}
	newConditions, newPhrases := 0, 0
	mayGo := false
	misread := map[int]bool{}       // phrases that a mistake names by themselves
	several := map[int]bool{}       // phrases for everyone, when there are more than one
	impossible := map[string]bool{} // conditions the rule language refuses
	before, after := contents(first.Rule), contents(second.Rule)
	for _, f := range faults {
		if f.Condition != "" {
			namedConditions[f.Condition] = true
		}
		if f.Phrase >= 0 {
			namedPhrases[f.Phrase], misread[f.Phrase] = true, true
		}
		switch f.Code {
		case noCondition, unknownID:
			newConditions++
		case noPhrase:
			newPhrases++
		case everyonePhrases:
			// Of several phrases for everyone one stays, and the mistake
			// does not say which. Without any there is room for one.
			for i, p := range first.Criteria {
				if slices.Contains(p.ConditionIDs, EveryoneID) {
					namedPhrases[i], several[i] = true, true
				}
			}
			if len(several) == 0 {
				newPhrases++
			}
		case badRule:
			if f.Condition != "" {
				impossible[f.Condition] = true
				break
			}
			// A mistake that names no condition. Either one has no id, and
			// it is that one. Or there are too many: then some may go, and
			// none may say something else.
			if slices.ContainsFunc(before, func(c content) bool { return c.id == "" }) {
				namedConditions[""] = true
			} else {
				mayGo = true
			}
		}
	}

	if first.Scope != second.Scope {
		return fmt.Sprintf("the scope was %s and is %s", first.Scope, second.Scope)
	}
	if first.Offer != second.Offer {
		return "the offer is another one"
	}
	if !slices.Equal(slices.Sorted(slices.Values(first.Channels)), slices.Sorted(slices.Values(second.Channels))) {
		return "the channels are others"
	}
	if first.Rule != nil && second.Rule != nil && first.Rule.Match != second.Rule.Match {
		return fmt.Sprintf("the conditions were joined by %s and are by %s", first.Rule.Match, second.Rule.Match)
	}

	// The conditions nobody named are all still there. What is left in the
	// second rule is new, and there may be one for each that was named and
	// one for each phrase that had none. Two conditions can say the same:
	// the one that kept its id is taken before another one.
	left := slices.Clone(after)
	named := 0
	gone := map[string]bool{}
	for _, c := range before {
		if namedConditions[c.id] {
			named++
			continue
		}
		at := slices.Index(left, c)
		if at < 0 {
			at = slices.IndexFunc(left, func(d content) bool { return d.says == c.says })
		}
		if at < 0 && mayGo {
			gone[c.id] = true
			continue
		}
		if at < 0 {
			return fmt.Sprintf("the condition %s is gone or says something else", c.says)
		}
		left = slices.Delete(left, at, at+1)
	}
	// The phrases nobody named are all still there, with the same role, the
	// same verdict and the same conditions, apart from the ones above.
	says := func(p Phrase, all []content, skip func(c content) bool) string {
		var points []string
		for _, c := range all {
			if slices.Contains(p.ConditionIDs, c.id) && !skip(c) {
				points = append(points, c.says)
			}
		}
		slices.Sort(points)
		return strings.Join([]string{string(spell(p.Text).letters), p.Role, p.Verdict, strings.Join(points, ",")}, "|")
	}
	rest := slices.Clone(second.Criteria)
	became := map[int]Phrase{}
	asked := map[string]bool{} // conditions that a phrase asked for
	kept := map[string]bool{}  // and those that one still asks for
	room := newPhrases
	for i, p := range first.Criteria {
		for _, id := range p.ConditionIDs {
			asked[id] = true
		}
		if namedPhrases[i] {
			for _, id := range p.ConditionIDs {
				kept[id] = true
			}
			if misread[i] || !several[i] {
				room++
				continue
			}
			// One of several for everyone, and quoted right: it is here
			// with the same words, whatever it is now, or it is gone.
			at := slices.IndexFunc(rest, func(q Phrase) bool { return slices.Equal(spell(q.Text).letters, spell(p.Text).letters) })
			if at >= 0 {
				became[i] = rest[at]
				rest = slices.Delete(rest, at, at+1)
			}
			continue
		}
		want := says(p, before, func(c content) bool { return namedConditions[c.id] || gone[c.id] })
		at := slices.IndexFunc(rest, func(q Phrase) bool {
			return says(q, after, func(c content) bool { return slices.Contains(left, c) }) == want
		})
		if at < 0 && slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return impossible[id] }) {
			// Its condition cannot be written as it was. To say that the
			// phrase cannot be used is an honest answer to that, and a
			// person decides; the other way round is never one.
			at = slices.IndexFunc(rest, func(q Phrase) bool {
				return slices.Equal(spell(q.Text).letters, spell(p.Text).letters) && q.Role == RoleAudience && q.Verdict != Mapped && len(q.ConditionIDs) == 0
			})
		} else {
			for _, id := range p.ConditionIDs {
				kept[id] = true
			}
		}
		if at < 0 {
			return fmt.Sprintf("the phrase %q is gone or was judged anew", p.Text)
		}
		became[i] = rest[at]
		rest = slices.Delete(rest, at, at+1)
	}
	// A condition whose phrases were all given up is gone, and nothing may
	// come in its place that no phrase asked for.
	for _, c := range before {
		if impossible[c.id] && asked[c.id] && !kept[c.id] {
			named--
		}
	}
	if room := named + newConditions; len(left) > room {
		return fmt.Sprintf("%d conditions are new, and the mistakes leave room for %d", len(left), room)
	}
	if len(rest) > room {
		return fmt.Sprintf("%d phrases are new, and the mistakes leave room for %d", len(rest), room)
	}

	// A mistake may name an open phrase, for a letter that is missing in
	// it, or a condition with a value that the catalogue does not have, for
	// its window. Both are for a person to decide about, and still are
	// afterwards, each by itself: a phrase that was open must not be settled
	// because another one is open now, and a made-up value must not come
	// back as a real one. So a phrase of the correction stands for one
	// phrase only, and one that a mistake named is looked for among those
	// that no other phrase took.
	for i, p := range first.Criteria {
		if !undecided(first, p) {
			continue
		}
		q, ok := became[i]
		if !ok {
			at := closest(p, rest)
			if at >= 0 {
				q, ok = rest[at], true
				rest = slices.Delete(rest, at, at+1)
			}
		}
		if !ok || !undecided(second, q) {
			return fmt.Sprintf("the phrase %q was for a person to decide about, and is not any more", p.Text)
		}
	}
	// The same for a made-up value that no phrase about the audience pointed
	// to: the phrase that it has now, or that stands in its place, is for a
	// person to decide about. Each such phrase stands for one condition.
	for _, c := range before {
		made := values(first.Rule, c.id)
		if len(made) == 0 || slices.ContainsFunc(first.Criteria, func(p Phrase) bool { return p.Role == RoleAudience && slices.Contains(p.ConditionIDs, c.id) }) {
			continue
		}
		at := slices.IndexFunc(rest, func(q Phrase) bool { return undecided(second, q) })
		if at < 0 {
			return fmt.Sprintf("the value %q was made up, and nobody is asked about it any more", made[0])
		}
		rest = slices.Delete(rest, at, at+1)
	}
	return ""
}

// undecided says whether a phrase is for a person to decide about: it is
// open, or it is about the audience and points to a value the catalogue does
// not have.
func undecided(a answer, p Phrase) bool {
	if p.Role != RoleAudience {
		return notMapped(p)
	}
	return p.Verdict != Mapped || a.Rule != nil && slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return len(values(a.Rule, id)) > 0 })
}

// closest returns the place of the phrase of a correction that stands for a
// phrase of the first answer: the one with the most words in common. A
// phrase that was misquoted comes back with other letters, and still with
// its words. A phrase of one word may have none left, and then it is the one
// with the fewest letters changed, if that is one letter or one in four. The
// endings of Turkish make many words half alike, so no more than that will
// do. It is -1 when there is none.
func closest(p Phrase, among []Phrase) int {
	best, most := -1, 0
	for i, q := range among {
		common := 0
		others := strings.Fields(plain(q.Text))
		for _, w := range strings.Fields(plain(p.Text)) {
			if slices.Contains(others, w) {
				common++
			}
		}
		if common > most {
			best, most = i, common
		}
	}
	if best >= 0 {
		return best
	}
	letters := spell(strings.ToLower(p.Text)).letters
	fewest := max(1, len(letters)/4) + 1
	for i, q := range among {
		if n := distance(letters, spell(strings.ToLower(q.Text)).letters); n < fewest {
			best, fewest = i, n
		}
	}
	return best
}

// distance returns how many letters have to be changed, added or taken out
// to make one text of another.
func distance(a, b []rune) int {
	before := make([]int, len(b)+1)
	for j := range before {
		before[j] = j
	}
	for i, r := range a {
		now := make([]int, len(b)+1)
		now[0] = i + 1
		for j, s := range b {
			change := before[j]
			if r != s {
				change++
			}
			now[j+1] = min(change, before[j+1]+1, now[j]+1)
		}
		before = now
	}
	return before[len(b)]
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
