package audience

import (
	"cmp"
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
		optional: map[string]bool{}, impossible: map[string]bool{}, shared: map[string]bool{},
		gone: map[string]bool{}, became: map[int]Phrase{},
	}
	for _, f := range faults {
		c.allow(f)
	}
	for _, look := range []func() string{c.outside, c.theConditions, c.thePhrases, c.theDemands, c.nobodys, c.theUndecided, c.theMadeUp} {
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
	conditions map[string]bool // conditions that a mistake names
	misread    map[int]bool    // phrases that a mistake names
	several    map[int]bool    // phrases for everyone, when a mistake is about how many there are
	optional   map[string]bool // conditions that may go, and may not change
	impossible map[string]bool // conditions the rule language refuses
	shared     map[string]bool // ids that several conditions have
	mayGo      bool            // any condition may go
	newPhrases int

	// What became of the conditions that no mistake names: which of them went,
	// and what the second answer has that is not one of them.
	gone map[string]bool
	left []content
	// What became of the phrases: the one of the second answer that stands for
	// each, and what the second answer has besides. One phrase stands for one.
	became map[int]Phrase
	rest   []Phrase
}

// allow notes what a mistake lets the correction change.
func (c *correction) allow(f Fault) {
	if f.Code == badRule && c.isShared(f.Condition) {
		// Several conditions have one id. They get their own, and say
		// what they said.
		c.shared[f.Condition] = true
		return
	}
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

// isShared says whether several conditions of the first answer have one id.
func (c *correction) isShared(id string) bool {
	n := 0
	for _, b := range c.before {
		if b.id == id {
			n++
		}
	}
	return n > 1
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
// that asked for both, and theDemands looks at that.
func (c *correction) theConditions() string {
	c.left = slices.Clone(c.after)
	for _, b := range c.before {
		if c.conditions[b.id] {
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

// thePhrases finds the phrase that stands for each one of the first answer. The
// ones nobody named are all still there, with the same role, the same verdict and
// the same conditions, apart from the conditions that a mistake names, that went,
// or that are new. The named ones are looked for among what is left then.
func (c *correction) thePhrases() string {
	c.rest = slices.Clone(c.second.Criteria)
	stands := func(i, at int) {
		c.became[i] = c.rest[at]
		c.rest = slices.Delete(c.rest, at, at+1)
	}
	for i, p := range c.first.Criteria {
		if c.misread[i] {
			continue
		}
		at := c.unchanged(p)
		if at < 0 && (c.several[i] || slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return c.impossible[id] })) {
			// One of several for everyone, or one whose condition cannot be
			// written as it was. It is here with the same words, and what it
			// may be now is looked at later.
			at = slices.IndexFunc(c.rest, p.sameWords)
		}
		if at < 0 && c.several[i] {
			continue
		}
		if at < 0 {
			return fmt.Sprintf("the phrase %q is gone or was judged anew", p.Text)
		}
		stands(i, at)
	}
	for _, find := range []func(p Phrase) int{func(p Phrase) int { return closest(p, c.rest) }, c.inOtherWords} {
		for i, p := range c.first.Criteria {
			if _, found := c.became[i]; found || !c.misread[i] {
				continue
			}
			if at := find(p); at >= 0 {
				stands(i, at)
			}
		}
	}
	return ""
}

// unchanged finds a phrase in the second answer as it was.
func (c *correction) unchanged(p Phrase) int {
	want := p.says(c.before, func(b content) bool { return c.conditions[b.id] || c.gone[b.id] || c.shared[b.id] })
	return slices.IndexFunc(c.rest, func(q Phrase) bool {
		return q.says(c.after, func(a content) bool {
			return slices.Contains(c.left, a) || slices.ContainsFunc(p.asks(c.before), func(b content) bool { return c.shared[b.id] && b.says == a.says })
		}) == want
	})
}

// inOtherWords finds a phrase that was misquoted and has no word left of what it
// was: one that asks for the same. In the place of a condition that the rule
// language refuses it asks for the same kind of thing, or it is open.
func (c *correction) inOtherWords(p Phrase) int {
	return slices.IndexFunc(c.rest, func(q Phrase) bool {
		return slices.ContainsFunc(p.asks(c.before), func(b content) bool {
			return c.impossible[b.id] && q.asksNothing() || slices.ContainsFunc(q.asks(c.after), func(a content) bool {
				return a.says == b.says || c.impossible[b.id] && a.kind == b.kind
			})
		})
	})
}

func (p Phrase) sameWords(q Phrase) bool {
	return slices.Equal(spell(p.Text).letters, spell(q.Text).letters)
}

// asksNothing says whether a phrase is about the audience and open, and so asks
// for no condition. A person decides about it.
func (p Phrase) asksNothing() bool {
	return p.Role == RoleAudience && p.Verdict != Mapped && len(p.ConditionIDs) == 0
}

// asks returns the conditions that a phrase points to.
func (p Phrase) asks(all []content) []content {
	return slices.DeleteFunc(slices.Clone(all), func(b content) bool { return !slices.Contains(p.ConditionIDs, b.id) })
}

// theDemands: no phrase asks for less than it did without a person being told,
// and none for more. In the place of a condition that a mistake names there may be
// a new one, and one for a phrase that had none. A phrase whose condition the rule
// language refuses has a new one for it, or it is open now. Then what it asked for
// besides may go with it. A refused condition that no phrase asked for may be put
// right as well, for whichever phrase asks for it now.
func (c *correction) theDemands() string {
	missing := 0 // misquoted phrases that nothing stands for
	beyond := 0  // new conditions that the mistake about a phrase does not explain
	for _, b := range c.before {
		if c.impossible[b.id] && !c.askedFor(b.id) {
			beyond--
		}
	}
	for i, p := range c.first.Criteria {
		q, found := c.became[i]
		if !found && c.misread[i] {
			missing++
		}
		if p.Role == RoleAudience && c.lost(p, q) && !q.asksNothing() {
			return fmt.Sprintf("the phrase %q lost a condition, and nothing says so", p.Text)
		}
		beyond += max(0, len(c.added(q))-c.mayAdd(p, q))
	}
	for _, q := range c.rest {
		beyond += len(c.added(q))
	}
	if beyond > 0 {
		return fmt.Sprintf("the mistakes leave no room for %d of the new conditions", beyond)
	}
	if room := missing + c.newPhrases; len(c.rest) > room {
		return fmt.Sprintf("%d phrases are new, and the mistakes leave room for %d", len(c.rest), room)
	}
	for _, b := range c.before {
		if c.gone[b.id] && !c.mayGo && !c.optional[b.id] && !c.allOpen(b.id) {
			return fmt.Sprintf("the condition %s is gone", b.says)
		}
	}
	return ""
}

// added returns the conditions a phrase of the second answer asks for that say
// something the first rule did not.
func (c *correction) added(q Phrase) []content {
	return slices.DeleteFunc(q.asks(c.after), func(a content) bool {
		return slices.ContainsFunc(c.before, func(b content) bool { return b.says == a.says })
	})
}

// lost says whether a phrase asked for a refused condition and has none in its
// place. What is in its place is new and about the same.
func (c *correction) lost(p, q Phrase) bool {
	added := c.added(q)
	for _, id := range p.ConditionIDs {
		if !c.impossible[id] {
			continue
		}
		at := slices.IndexFunc(added, func(a content) bool {
			return slices.ContainsFunc(c.before, func(b content) bool { return b.id == id && b.kind == a.kind })
		})
		if at < 0 {
			return true
		}
		added = slices.Delete(added, at, at+1)
	}
	return false
}

// mayAdd is how many new conditions the mistakes allow a phrase to have: one for
// each that a mistake names or that is missing, less those of the first answer
// that it asks for only now.
func (c *correction) mayAdd(p, q Phrase) int {
	if p.Role != RoleAudience {
		return 0
	}
	n := 0
	if len(p.ConditionIDs) == 0 && p.Verdict == Mapped {
		n = 1
	}
	for _, id := range p.ConditionIDs {
		if c.conditions[id] || !slices.ContainsFunc(c.before, func(b content) bool { return b.id == id }) {
			n++
		}
	}
	had := p.asks(c.before)
	found := slices.DeleteFunc(q.asks(c.after), func(a content) bool {
		same := func(b content) bool { return b.says == a.says }
		return slices.ContainsFunc(had, same) || !slices.ContainsFunc(c.before, same)
	})
	return max(0, n-len(found))
}

// nobodys looks at the conditions that no phrase about the audience asked for. One
// may go, and nobody misses it. But a phrase that had no condition, or that asks
// for one only now, most likely belongs to it: with one of those it is still
// there, or the phrase is open.
func (c *correction) nobodys() string {
	asks := func(p Phrase) bool { return p.Role == RoleAudience && p.Verdict == Mapped }
	looking := slices.ContainsFunc(c.rest, asks)
	for i, p := range c.first.Criteria {
		q := c.became[i]
		looking = looking || asks(p) && len(p.asks(c.before)) == 0 && !q.asksNothing() || p.Role != RoleAudience && asks(q)
	}
	for _, b := range c.before {
		if looking && !c.askedFor(b.id) && !slices.ContainsFunc(c.after, func(a content) bool {
			return a.says == b.says || c.impossible[b.id] && a.kind == b.kind
		}) {
			return fmt.Sprintf("the condition %s is gone, and a phrase asks for something else", b.says)
		}
	}
	return ""
}

// askedFor says whether a phrase about the audience pointed to a condition.
func (c *correction) askedFor(id string) bool {
	return slices.ContainsFunc(c.first.Criteria, func(p Phrase) bool { return p.Role == RoleAudience && slices.Contains(p.ConditionIDs, id) })
}

// allOpen says whether the phrases that asked for a condition are open now, all
// of them.
func (c *correction) allOpen(id string) bool {
	asked := false
	for i, p := range c.first.Criteria {
		if p.Role == RoleAudience && slices.Contains(p.ConditionIDs, id) {
			if !c.became[i].asksNothing() {
				return false
			}
			asked = true
		}
	}
	return asked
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
	for i, p := range c.first.Criteria {
		if !undecided(c.first, p) || p.Verdict == Mapped && slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return c.shared[id] }) {
			continue // which of the conditions with one id is its own, nobody can say
		}
		if q, found := c.became[i]; !found || !undecided(c.second, q) {
			return fmt.Sprintf("the phrase %q was for a person to decide about, and is not any more", p.Text)
		}
	}
	return ""
}

// theMadeUp is the same for a made-up value that no phrase about the audience
// pointed to. Either its condition is still there, and a phrase points to it now.
// Or it is gone, and an open phrase stands in its place, one for each value.
func (c *correction) theMadeUp() string {
	for _, b := range c.before {
		made := values(c.first.Rule, b.id)
		if len(made) == 0 || c.askedFor(b.id) {
			continue
		}
		if slices.ContainsFunc(c.after, func(a content) bool { return a.says == b.says }) || c.openBefore(made) {
			continue
		}
		at := slices.IndexFunc(c.rest, func(q Phrase) bool { return undecided(c.second, q) })
		if at < 0 {
			return fmt.Sprintf("the value %q was made up, and nobody is asked about it any more", made[0])
		}
		c.rest = slices.Delete(c.rest, at, at+1)
	}
	return ""
}

// openBefore says whether a phrase that holds the words of a made-up value was
// there in the first answer and is open in the second.
func (c *correction) openBefore(made []string) bool {
	for _, q := range c.became {
		if q.asksNothing() && slices.ContainsFunc(made, func(value string) bool { return beginsIn(q.Text, value) }) {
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

// content is one condition: its id, what it is about, and all that it says without
// the id.
type content struct{ id, kind, says string }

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
		out[i] = content{id, cmp.Or(c.Field, c.Event, c.Type), string(encoded)}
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
