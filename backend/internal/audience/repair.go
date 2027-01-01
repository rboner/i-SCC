package audience

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// overreach says what a correction changed that it was not asked to change,
// or nothing. Told that one phrase is misquoted, a model can also "correct"
// a phrase it had honestly marked as unclear, and the marketer would never
// hear of it.
//
// Every phrase of the first answer is still there, and asks for what it asked
// for, no less and no more. Conditions are compared by what they say and not by
// their ids, which a correction may hand out anew. A mistake allows this much:
// other words for a phrase that was misquoted, a condition for a phrase that had
// none, a phrase for a condition that had none, and in the place of a condition
// that the rule language refuses the same one with other numbers. A phrase that a mistake
// is about may also be given up: it is open then, and a person decides. In doubt
// the correction is refused, and the marketer writes the brief anew.
func overreach(first, second answer, faults []Fault) string {
	c := correction{
		first: first, second: second,
		before: contents(first.Rule), after: contents(second.Rule),
		named: map[int]bool{}, refused: map[string]bool{}, became: map[int]Phrase{},
	}
	for _, f := range faults {
		c.allow(f)
	}
	c.pair()
	for _, look := range []func() string{c.outside, c.thePhrases, c.theConditions} {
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
	named   map[int]bool    // phrases that a mistake is about
	refused map[string]bool // conditions that the rule language refuses
	tooMany bool            // conditions, so that some may go

	// The phrase of the second answer that stands for each one of the first, and
	// what the second answer has besides. One phrase stands for one.
	became map[int]Phrase
	rest   []Phrase
}

// allow notes what a mistake lets the correction change.
func (c *correction) allow(f Fault) {
	if f.Phrase >= 0 {
		c.named[f.Phrase] = true
	}
	switch f.Code {
	case everyonePhrases:
		// Of several phrases for everyone one stays, and the mistake
		// does not say which.
		for i, p := range c.first.Criteria {
			if slices.Contains(p.ConditionIDs, EveryoneID) {
				c.named[i] = true
			}
		}
	case badRule:
		switch len(pointedTo(c.before, f.Condition)) {
		case 0:
			c.tooMany = len(c.before) > segment.MaxConditions
		case 1:
			c.refused[f.Condition] = f.Condition != ""
		} // of several with one id each still says what it said
	}
}

// pair finds the phrase that stands for each one of the first answer: the one with
// the same words, or else the closest, or else one that asks for the same.
func (c *correction) pair() {
	c.rest = slices.Clone(c.second.Criteria)
	for _, find := range []func(p Phrase) int{
		func(p Phrase) int { return slices.IndexFunc(c.rest, p.sameWords) },
		func(p Phrase) int { return closest(p, c.rest) },
		func(p Phrase) int {
			return slices.IndexFunc(c.rest, func(q Phrase) bool {
				return slices.ContainsFunc(pointedTo(c.before, p.ConditionIDs...), func(b content) bool {
					return slices.ContainsFunc(pointedTo(c.after, q.ConditionIDs...), c.still(b))
				})
			})
		},
	} {
		for i, p := range c.first.Criteria {
			if _, found := c.became[i]; found {
				continue
			}
			if at := find(p); at >= 0 {
				c.became[i] = c.rest[at]
				c.rest = slices.Delete(c.rest, at, at+1)
			}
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

// thePhrases looks at each phrase and at what stands for it.
func (c *correction) thePhrases() string {
	missing := 0
	for i, p := range c.first.Criteria {
		q, found := c.became[i]
		if !found && !slices.Contains(p.ConditionIDs, EveryoneID) {
			missing++ // of several for everyone one may go, and nothing comes for it
		}
		switch refused := slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return c.refused[id] }); {
		case undecided(c.first, p) && !undecided(c.second, q):
			return fmt.Sprintf("the phrase %q was for a person to decide about, and is not any more", p.Text)
		case !c.named[i] && !p.sameWords(q), !found && p.Role == RoleAudience && c.hidden(p):
			return fmt.Sprintf("the phrase %q is gone", p.Text)
		case q.open() && (c.named[i] || refused || p.open()):
			continue
		case found && q.Role != p.Role && q.Role != RoleAudience && (p.Role != RoleAudience || q.Role != RoleOther):
			return fmt.Sprintf("the phrase %q had the role %s, and has the role %s", p.Text, p.Role, q.Role)
		case !c.named[i] && (p.Role != q.Role || p.Verdict != q.Verdict):
			return fmt.Sprintf("the phrase %q was judged anew", p.Text)
		}
		if changed := c.demands(p, q); changed != "" {
			return changed
		}
	}
	others := 0 // new phrases that are not about the audience, and could hide that a part of the brief was not used
	for _, q := range c.rest {
		if changed := c.demands(Phrase{Text: q.Text}, q); changed != "" {
			return changed
		}
		if q.Role != RoleAudience {
			others++
		}
	}
	if others > missing {
		return fmt.Sprintf("%d phrases are new, and the mistakes leave room for %d", others, missing)
	}
	return ""
}

// hidden says whether the words of a phrase that is gone stand in another one, so
// that nothing says they were not used.
func (c *correction) hidden(p Phrase) bool {
	return slices.ContainsFunc(c.second.Criteria, func(q Phrase) bool { return spell(q.Text).find(spell(p.Text), 0) >= 0 })
}

// demands compares what a phrase asked for with what it asks for now. One that had
// no condition may have one, and more only when nobody had asked for them.
func (c *correction) demands(p, q Phrase) string {
	asks := pointedTo(c.after, q.ConditionIDs...)
	had, most := 0, 0
	known := 0 // of what it had and of what nobody had asked for
	if p.Role == RoleAudience {
		ids := slices.DeleteFunc(slices.Compact(slices.Sorted(slices.Values(p.ConditionIDs))), func(id string) bool { return id == EveryoneID })
		had, most = len(ids), max(1, len(ids))
		for _, id := range ids {
			was := pointedTo(c.before, id)
			if len(was) == 0 {
				continue // the id was the mistake
			}
			known++
			if !c.tooMany && !slices.ContainsFunc(was, func(b content) bool { return slices.ContainsFunc(asks, c.still(b)) }) {
				return fmt.Sprintf("the phrase %q does not ask for %s any more, and nothing says so", p.Text, was[0].says)
			}
		}
	}
	for _, b := range c.before {
		if !c.askedFor(b.id) && slices.ContainsFunc(asks, c.still(b)) {
			known++
		}
	}
	switch {
	case len(asks) < had && !c.tooMany:
		return fmt.Sprintf("the phrase %q asks for less than it did, and nothing says so", p.Text)
	case len(asks) > max(most, known):
		return fmt.Sprintf("the phrase %q asks for more than it did", p.Text)
	}
	return ""
}

// theConditions: no condition that the brief has goes without a person being told.
// Of too many any may go. And none is there that no mistake explains.
func (c *correction) theConditions() string {
	missing := 0 // conditions that phrases should have had
	for _, p := range c.first.Criteria {
		if p.Role == RoleAudience && p.Verdict == Mapped {
			missing += max(0, max(1, len(p.ConditionIDs))-len(pointedTo(c.before, p.ConditionIDs...)))
		}
	}
	if more := len(c.after) - len(c.before); more > missing {
		return fmt.Sprintf("there are %d conditions more, and the mistakes leave room for %d", more, missing)
	}
	for _, a := range c.after {
		if c.tooMany && !slices.ContainsFunc(c.before, func(b content) bool { return b.says == a.says }) {
			return fmt.Sprintf("the condition %s is new", a.says)
		}
	}
	for _, b := range c.before {
		if !c.tooMany && !slices.ContainsFunc(c.after, c.still(b)) && !c.told(b) {
			return fmt.Sprintf("the condition %s is gone, and nothing says so", b.says)
		}
	}
	return ""
}

// told says whether a person is asked about a condition that is gone. The phrases
// that asked for it are all open then. When none did, one was opened for it, and for
// a made-up value it is one that has its words. A condition whose words no phrase has
// was the model's own, and may just go. A number has no words to look for.
func (c *correction) told(b content) bool {
	asked, opened := false, slices.ContainsFunc(c.rest, Phrase.open)
	for i, p := range c.first.Criteria {
		q := c.became[i]
		if p.Role == RoleAudience && slices.Contains(p.ConditionIDs, b.id) {
			if asked = true; !q.open() {
				return false
			}
		}
		opened = opened || q.open() && !p.open()
	}
	if asked {
		return true
	}
	hasIt := func(q Phrase) bool {
		return slices.ContainsFunc(b.words, func(word string) bool { return beginsIn(q.Text, word) })
	}
	if len(values(c.first.Rule, b.id)) > 0 {
		return slices.ContainsFunc(c.second.Criteria, func(q Phrase) bool { return q.open() && hasIt(q) })
	}
	return opened || len(b.words) > 0 && !slices.ContainsFunc(slices.Concat(c.first.Criteria, c.second.Criteria), hasIt)
}

// still says whether a condition is the one it is given: it says the same, or it is
// new and has other numbers than one that the rule language refuses. How many times
// at least stays when it was right, because no warning would say that it is gone.
func (c *correction) still(b content) func(a content) bool {
	return func(a content) bool {
		return a.says == b.says || c.refused[b.id] && a.about == b.about && (b.times == 0 || a.times == b.times) &&
			!slices.ContainsFunc(c.before, func(other content) bool { return other.says == a.says })
	}
}

// askedFor says whether a phrase about the audience pointed to a condition.
func (c *correction) askedFor(id string) bool {
	return slices.ContainsFunc(c.first.Criteria, func(p Phrase) bool { return p.Role == RoleAudience && slices.Contains(p.ConditionIDs, id) })
}

// open says whether a phrase is about the audience and for a person to decide
// about, whatever it points to.
func (p Phrase) open() bool { return p.Role == RoleAudience && p.Verdict != Mapped }

func (p Phrase) sameWords(q Phrase) bool {
	return slices.Equal(spell(p.Text).letters, spell(q.Text).letters)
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

// content is one condition: its id, what it says without its numbers, all that it
// says without the id, how many times at least when that is right, and the words in
// it that a brief can have.
type content struct {
	id, about, says string
	times           int
	words           []string
}

// pointedTo returns the conditions with some ids.
func pointedTo(all []content, ids ...string) []content {
	return slices.DeleteFunc(slices.Clone(all), func(b content) bool { return !slices.Contains(ids, b.id) })
}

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
		says := encoded(c)
		times := 0
		if c.Operator == "happened" && c.MinCount != nil {
			times = max(0, *c.MinCount)
		}
		c.Value, c.WithinDays, c.MinCount = nil, nil, nil
		out[i] = content{id, encoded(c), says, times, wordsOf(c)}
	}
	return out
}

// wordsOf returns the values of a condition with their other names: a brief says
// "gümüş" where the rule has "silver".
func wordsOf(c segment.Condition) []string {
	var out []string
	add := func(field, value string) {
		out = append(out, value)
		if name, ok := catalog.Resolve(field, value); ok {
			out = append(append(out, name), catalog.Synonyms(field, name)...)
		}
	}
	for _, v := range c.Values {
		add(c.Field, v)
	}
	if c.Category != "" {
		add(catalog.Category, c.Category)
	}
	return out
}

func encoded(c segment.Condition) string {
	b, err := json.Marshal(c)
	if err != nil {
		panic(err) // strings and numbers always encode
	}
	return string(b)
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
