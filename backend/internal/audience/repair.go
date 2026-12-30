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
	wholeRule := false
	for _, f := range faults {
		if f.Condition != "" {
			namedConditions[f.Condition] = true
		}
		if f.Phrase >= 0 {
			namedPhrases[f.Phrase] = true
		}
		switch f.Code {
		case noCondition, unknownID:
			newConditions++
		case noPhrase, everyonePhrases:
			newPhrases++
		case badRule:
			// A mistake of the rule as a whole: two conditions with one id,
			// too many of them. It names no condition that could be compared.
			wholeRule = wholeRule || f.Condition == ""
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
	// one for each phrase that had none.
	before, after := contents(first.Rule), contents(second.Rule)
	left := map[string]string{}
	for id, says := range after {
		left[id] = says
	}
	for id, says := range before {
		if namedConditions[id] || wholeRule {
			continue
		}
		same := ""
		for other, s := range left {
			if s == says {
				same = other
				break
			}
		}
		if same == "" {
			return fmt.Sprintf("the condition %s is gone or says something else", says)
		}
		delete(left, same)
	}
	named := 0 // counted in the rule: two conditions can have been given one id
	if first.Rule != nil {
		for _, c := range first.Rule.Conditions {
			if namedConditions[c.ID] {
				named++
			}
		}
	}
	if room := named + newConditions; len(left) > room && !wholeRule {
		return fmt.Sprintf("%d conditions are new, and the mistakes leave room for %d", len(left), room)
	}

	// The phrases nobody named are all still there, with the same role, the
	// same verdict and the same conditions, apart from the ones above.
	says := func(p Phrase, all map[string]string, skip func(id string) bool) string {
		var points []string
		for _, id := range p.ConditionIDs {
			if !skip(id) {
				points = append(points, all[id])
			}
		}
		slices.Sort(points)
		return strings.Join([]string{string(spell(p.Text).letters), p.Role, p.Verdict, strings.Join(points, ",")}, "|")
	}
	isNew := func(id string) bool { _, ok := left[id]; return ok }
	rest := slices.Clone(second.Criteria)
	for i, p := range first.Criteria {
		if namedPhrases[i] {
			continue
		}
		want := says(p, before, func(id string) bool { return namedConditions[id] || wholeRule })
		at := slices.IndexFunc(rest, func(q Phrase) bool {
			return says(q, after, func(id string) bool { return isNew(id) || wholeRule }) == want
		})
		if at < 0 {
			return fmt.Sprintf("the phrase %q is gone or was judged anew", p.Text)
		}
		rest = slices.Delete(rest, at, at+1)
	}
	if room := len(namedPhrases) + newPhrases; len(rest) > room {
		return fmt.Sprintf("%d phrases are new, and the mistakes leave room for %d", len(rest), room)
	}

	// A mistake may name an open phrase, for a letter that is missing in
	// it. It is still open afterwards.
	if a, b := open(first.Criteria), open(second.Criteria); b < a {
		return fmt.Sprintf("%d phrases were open and %d are", a, b)
	}
	return ""
}

func open(phrases []Phrase) int {
	n := 0
	for _, p := range phrases {
		if p.Role == RoleAudience && p.Verdict != Mapped {
			n++
		}
	}
	return n
}

// contents returns, by id, what each condition says, without the id.
func contents(r *segment.Rule) map[string]string {
	out := map[string]string{}
	if r == nil {
		return out
	}
	for _, c := range r.Conditions {
		id := c.ID
		c.ID = ""
		c.Values = slices.Sorted(slices.Values(c.Values))
		encoded, err := json.Marshal(c)
		if err != nil {
			panic(err) // strings and numbers always encode
		}
		out[id] = string(encoded)
	}
	return out
}
