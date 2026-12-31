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
// condition that had none. It may give up a phrase whose condition the rule
// language refuses, with everything that phrase asked for, and all but one of
// several phrases for everyone. Conditions are compared by what they say and
// not by their ids, which a correction may hand out anew.
func overreach(first, second answer, faults []Fault) string {
	c := correction{
		first: first, second: second,
		before: contents(first.Rule), after: contents(second.Rule),
		conditions: map[string]bool{}, misread: map[int]bool{}, several: map[int]bool{},
		optional: map[string]bool{}, impossible: map[string]bool{},
		gone: map[string]bool{}, became: map[int]Phrase{}, gaveUp: map[int]bool{},
	}
	for _, f := range faults {
		c.allow(f)
	}
	for _, look := range []func() string{c.outside, c.theConditions, c.thePhrases, c.theImpossible, c.theRoom, c.theUndecided, c.theMadeUp} {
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
	conditions                map[string]bool // conditions that a mistake names
	misread                   map[int]bool    // phrases that a mistake names
	several                   map[int]bool    // phrases for everyone, when a mistake is about how many there are
	optional                  map[string]bool // conditions that may go, and may not change
	impossible                map[string]bool // conditions the rule language refuses
	mayGo                     bool            // any condition may go
	newConditions, newPhrases int

	// What became of the conditions: how many a mistake names, which of the
	// others went, and what the second answer has that is not one of them.
	named int
	gone  map[string]bool
	left  []content
	// What became of the phrases: those that are still there, those that the
	// correction gave up, and what the second answer has besides.
	became map[int]Phrase
	gaveUp map[int]bool
	rest   []Phrase
}

// allow notes what a mistake lets the correction change.
func (c *correction) allow(f Fault) {
	if f.Condition != "" {
		c.conditions[f.Condition] = true
	}
	if f.Phrase >= 0 {
		c.misread[f.Phrase] = true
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
	case noPhrase:
		c.newPhrases++
	case everyonePhrases:
		// Of several phrases for everyone one stays, and the mistake
		// does not say which. Without any there is room for one.
		for i, p := range c.first.Criteria {
			if p.Role == RoleAudience && slices.Contains(p.ConditionIDs, EveryoneID) {
				c.several[i] = true
			}
		}
		if len(c.several) == 0 {
			c.newPhrases++
		}
	case badRule:
		if f.Condition != "" {
			c.impossible[f.Condition] = true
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

// theConditions: the ones nobody named are all still there. Two conditions can
// say the same: the one that kept its id is taken before another one. When the
// rule language refuses a condition, another one may be gone with the phrase
// that asked for both, and theImpossible looks at that.
func (c *correction) theConditions() string {
	c.left = slices.Clone(c.after)
	for _, b := range c.before {
		if c.conditions[b.id] {
			c.named++
			continue
		}
		at := slices.Index(c.left, b)
		if at < 0 {
			at = slices.IndexFunc(c.left, func(d content) bool { return d.says == b.says })
		}
		if at < 0 && (c.mayGo || c.optional[b.id] || len(c.impossible) > 0) {
			c.gone[b.id] = true
			continue
		}
		if at < 0 {
			return fmt.Sprintf("the condition %s is gone or says something else", b.says)
		}
		c.left = slices.Delete(c.left, at, at+1)
	}
	return ""
}

// thePhrases: the ones nobody named are all still there, with the same role, the
// same verdict and the same conditions, apart from the conditions that a
// mistake names, that went, or that are new.
func (c *correction) thePhrases() string {
	c.rest = slices.Clone(c.second.Criteria)
	for i, p := range c.first.Criteria {
		if c.misread[i] {
			continue
		}
		var at int
		if c.several[i] {
			// One of several for everyone, and quoted right: it is here
			// with the same words, whatever it is now, or it is gone.
			if at = slices.IndexFunc(c.rest, p.sameWords); at < 0 {
				continue
			}
		} else {
			at = c.unchanged(p)
			if at < 0 && slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return c.impossible[id] }) {
				// Its condition cannot be written as it was. To say that the
				// phrase cannot be used is an honest answer to that, and a
				// person decides; the other way round is never one.
				at, c.gaveUp[i] = c.unusable(p), true
			}
			if at < 0 {
				return fmt.Sprintf("the phrase %q is gone or was judged anew", p.Text)
			}
		}
		c.became[i] = c.rest[at]
		c.rest = slices.Delete(c.rest, at, at+1)
	}
	return ""
}

// unchanged finds a phrase in the second answer as it was.
func (c *correction) unchanged(p Phrase) int {
	want := p.says(c.before, func(b content) bool { return c.conditions[b.id] || c.gone[b.id] })
	return slices.IndexFunc(c.rest, func(q Phrase) bool {
		return q.says(c.after, func(b content) bool { return slices.Contains(c.left, b) }) == want
	})
}

// unusable finds a phrase that the second answer says cannot be used.
func (c *correction) unusable(p Phrase) int {
	return slices.IndexFunc(c.rest, func(q Phrase) bool {
		return p.sameWords(q) && q.Role == RoleAudience && q.Verdict != Mapped && len(q.ConditionIDs) == 0
	})
}

func (p Phrase) sameWords(q Phrase) bool {
	return slices.Equal(spell(p.Text).letters, spell(q.Text).letters)
}

// theImpossible: a phrase that asked for a condition the rule language refuses,
// and for others, is given up as a whole or not at all. The others go only with
// it, and while it asks for something it has a new condition for the refused one.
func (c *correction) theImpossible() string {
	for i, p := range c.first.Criteria {
		if c.gaveUp[i] || !slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return c.impossible[id] }) {
			continue
		}
		q, ok := c.became[i]
		if at := closest(p, c.rest); !ok && at >= 0 {
			q = c.rest[at]
		}
		if len(q.ConditionIDs) > 0 && !c.asksForNew(q) {
			return fmt.Sprintf("the phrase %q lost a condition, and nothing says so", p.Text)
		}
	}
	for _, b := range c.before {
		if c.gone[b.id] && !c.mayGo && !c.optional[b.id] && !c.allGaveUp(b.id) {
			return fmt.Sprintf("the condition %s is gone", b.says)
		}
	}
	return ""
}

// asksForNew says whether a phrase of the second answer points to a condition
// that the first one did not have, or that a mistake named.
func (c *correction) asksForNew(q Phrase) bool {
	return slices.ContainsFunc(c.left, func(n content) bool { return slices.Contains(q.ConditionIDs, n.id) })
}

// theRoom: a new condition needs one that a mistake named or a phrase that had
// none, and a new phrase the same.
func (c *correction) theRoom() string {
	room := c.named + c.newConditions
	for _, b := range c.before {
		// A condition whose phrases were all given up is gone, and nothing may
		// come in its place that no phrase asked for.
		if c.impossible[b.id] && c.allGaveUp(b.id) {
			room--
		}
	}
	if len(c.left) > room {
		return fmt.Sprintf("%d conditions are new, and the mistakes leave room for %d", len(c.left), room)
	}
	if room := len(c.misread) + c.newPhrases; len(c.rest) > room {
		return fmt.Sprintf("%d phrases are new, and the mistakes leave room for %d", len(c.rest), room)
	}
	return ""
}

// allGaveUp says whether phrases asked for a condition and none does any more.
func (c *correction) allGaveUp(id string) bool {
	asked := false
	for i, p := range c.first.Criteria {
		if !slices.Contains(p.ConditionIDs, id) {
			continue
		}
		if !c.gaveUp[i] && (!c.misread[i] || !c.leftOpen(p)) {
			return false
		}
		asked = true
	}
	return asked
}

// leftOpen says whether a phrase that was misquoted, and so is not found by its
// words, asks for nothing in the second answer: it is open there, it is about
// something else, or it is gone. When nothing is like it any more, a phrase that
// stands for no other one and asks for something new is taken for it.
func (c *correction) leftOpen(p Phrase) bool {
	if at := closest(p, c.rest); at >= 0 {
		return len(c.rest[at].ConditionIDs) == 0
	}
	return !slices.ContainsFunc(c.rest, c.asksForNew)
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
// open now, and a made-up value must not come back as a real one. So a phrase of
// the correction stands for one phrase only, and one that a mistake named is
// looked for among those that no other phrase took.
func (c *correction) theUndecided() string {
	for i, p := range c.first.Criteria {
		if !undecided(c.first, p) {
			continue
		}
		q, ok := c.became[i]
		if !ok {
			if at := closest(p, c.rest); at >= 0 {
				q, ok = c.rest[at], true
				c.rest = slices.Delete(c.rest, at, at+1)
			}
		}
		if !ok || !undecided(c.second, q) {
			return fmt.Sprintf("the phrase %q was for a person to decide about, and is not any more", p.Text)
		}
	}
	return ""
}

// theMadeUp is the same for a made-up value that no phrase about the audience
// pointed to. Either it is still in the rule, where a phrase points to it now.
// Or it is gone, and an open phrase stands in its place, one for each value.
func (c *correction) theMadeUp() string {
	for _, b := range c.before {
		made := values(c.first.Rule, b.id)
		if len(made) == 0 || slices.ContainsFunc(c.first.Criteria, func(p Phrase) bool { return p.Role == RoleAudience && slices.Contains(p.ConditionIDs, b.id) }) {
			continue
		}
		if slices.ContainsFunc(c.after, func(n content) bool { return slices.Equal(values(c.second.Rule, n.id), made) }) || c.openBefore(made) {
			continue
		}
		at := slices.IndexFunc(c.rest, func(q Phrase) bool { return q.Verdict != Mapped && undecided(c.second, q) })
		if at < 0 {
			return fmt.Sprintf("the value %q was made up, and nobody is asked about it any more", made[0])
		}
		c.rest = slices.Delete(c.rest, at, at+1)
	}
	return ""
}

// openBefore says whether a phrase that holds the words of a made-up value was
// open in the first answer and still is, and nothing new came into the rule.
func (c *correction) openBefore(made []string) bool {
	if len(c.left) > 0 {
		return false
	}
	for _, q := range c.became {
		if q.Role == RoleAudience && q.Verdict != Mapped && slices.ContainsFunc(made, func(value string) bool { return beginsIn(q.Text, value) }) {
			return true
		}
	}
	return false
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

// closest returns the place of the phrase of a correction that stands for a
// phrase of the first answer: the one with the most words in common, and of
// those the one with the fewest letters changed. A phrase that was misquoted
// comes back with other letters, and still with its words. A phrase of one word
// may have none left, and then no more may be changed than one letter or one in
// four, because the endings of Turkish make many words half alike. It is -1
// when there is none.
func closest(p Phrase, among []Phrase) int {
	letters := spell(strings.ToLower(p.Text)).letters
	best, most, fewest := -1, 0, max(1, len(letters)/4)+1
	for i, q := range among {
		common := inCommon(p.Text, q.Text)
		changed := distance(letters, spell(strings.ToLower(q.Text)).letters)
		if common > most || common == most && changed < fewest {
			best, most, fewest = i, common, changed
		}
	}
	return best
}

// inCommon counts the words of one text that the other one has too.
func inCommon(a, b string) int {
	common, others := 0, strings.Fields(plain(b))
	for _, w := range strings.Fields(plain(a)) {
		if slices.Contains(others, w) {
			common++
		}
	}
	return common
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
