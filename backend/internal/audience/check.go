package audience

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Fault is a mechanical mistake in an answer: one the model can correct when
// it is told, and that says nothing about the brief.
type Fault struct {
	Code string
	// Phrase is the place of the phrase it is about, or -1.
	Phrase int
	// Condition is the id of the condition it is about, or empty.
	Condition string
	// Message is what the model is told.
	Message string
}

// The codes of the faults, as they are written into llm_calls.
const (
	badRule         = "rule"
	notInBrief      = "phrase_not_in_brief"
	noPhrase        = "condition_without_phrase"
	noCondition     = "phrase_without_condition"
	unknownID       = "unknown_condition_id"
	needlessID      = "needless_condition_id"
	everyonePhrases = "everyone_phrases"
)

// check compares an answer with the catalogue and with the brief. An answer
// with a fault is not used. The numbers are those of section 8 of the plan;
// the first check, how the answer ended, is made before there is one.
func check(a answer, brief string) (Reading, []Fault) {
	r := Reading{Phrases: clonePhrases(a.Criteria), Segment: segment.Segment{Scope: a.Scope, Rule: a.Rule}, Offer: a.Offer, Warnings: []Warning{}}
	for _, channel := range []string{broker.SMS, broker.Email} {
		if slices.Contains(a.Channels, channel) {
			r.Channels = append(r.Channels, channel)
		}
	}
	c := checking{answer: a}
	var unknown map[string]string
	r.Segment, unknown = c.rule(r.Segment)
	c.quotes(brief)
	pointed := c.conditions()
	c.phrases(pointed)
	if len(c.faults) > 0 {
		return r, c.faults
	}
	if len(unknown) > 0 {
		r.openUnknown(a.Rule, unknown)
	}
	r.askAboutPeople()
	r.Warnings = append(r.Warnings, r.mayNameOthers()...)
	r.Warnings = append(r.Warnings, warnings(r, brief)...)
	return r, nil
}

// checking is an answer that is being checked, with the faults so far.
type checking struct {
	answer
	faults []Fault
}

func (c *checking) fault(code string, phrase int, condition, format string, args ...any) {
	c.faults = append(c.faults, Fault{Code: code, Phrase: phrase, Condition: condition, Message: fmt.Sprintf(format, args...)})
}

// rule is check 2: the rule against the catalogue. No rule at all is an
// answer, and what it means depends on the phrases. unknown has the conditions
// with a value that the catalogue does not have, which is no fault.
func (c *checking) rule(s segment.Segment) (checked segment.Segment, unknown map[string]string) {
	if c.Scope == segment.Filtered && c.Rule == nil {
		return s, nil
	}
	unknown = map[string]string{}
	checked, problems := segment.Check(s)
	for _, p := range problems {
		if p.Kind == segment.UnknownValue {
			unknown[p.ConditionID] = p.Message
			continue
		}
		c.fault(badRule, -1, p.ConditionID, "the rule: %s", p)
	}
	return checked, unknown
}

// quotes is check 3: every phrase stands in the brief.
func (c *checking) quotes(brief string) {
	text := spell(brief)
	for i, p := range c.Criteria {
		if text.find(spell(p.Text), 0) < 0 {
			c.fault(notInBrief, i, "", "criteria[%d]: %q does not stand in the brief letter by letter", i, p.Text)
		}
	}
}

// conditions is check 4: a phrase about the audience stands behind every
// condition. It returns how many such phrases point to each id.
func (c *checking) conditions() (pointed map[string]int) {
	pointed = map[string]int{}
	for _, p := range c.Criteria {
		if p.Role == RoleAudience {
			for _, id := range p.ConditionIDs {
				pointed[id]++
			}
		}
	}
	if c.Rule != nil {
		for _, condition := range c.Rule.Conditions {
			if pointed[condition.ID] == 0 {
				c.fault(noPhrase, -1, condition.ID, "the condition %q: no audience phrase points to it", condition.ID)
			}
		}
	}
	return pointed
}

// phrases is check 5: a mapped phrase about the audience points to a
// condition, and no other phrase does.
func (c *checking) phrases(pointed map[string]int) {
	has := conditionIDs(segment.Segment{Scope: c.Scope, Rule: c.Rule})
	for i, p := range c.Criteria {
		if p.Role != RoleAudience || p.Verdict != Mapped {
			if len(p.ConditionIDs) > 0 {
				c.fault(needlessID, i, "", "criteria[%d]: %q is not a mapped audience phrase, so its condition_ids must be empty", i, p.Text)
			}
			continue
		}
		if len(p.ConditionIDs) == 0 {
			c.fault(noCondition, i, "", "criteria[%d]: %q is a mapped audience phrase and points to no condition", i, p.Text)
		}
		for _, id := range p.ConditionIDs {
			if !has[id] {
				c.fault(unknownID, i, "", "criteria[%d]: %q points to %q, which is no condition of the rule", i, p.Text, id)
			}
		}
	}
	if c.Scope == segment.Everyone && pointed[EveryoneID] != 1 {
		c.fault(everyonePhrases, -1, "", "the scope is everyone, so exactly one audience phrase must point to %q, and %d do", EveryoneID, pointed[EveryoneID])
	}
}

// openUnknown is for a value that the catalogue does not have. It is not sent
// back: asked again, the model could turn an invented value into a real one,
// and nobody would know. The phrase becomes unclear, and a person decides.
func (r *Reading) openUnknown(rule *segment.Rule, unknown map[string]string) {
	r.Segment = without(r.Segment, func(id string) bool { return unknown[id] != "" })
	for i := range r.Phrases {
		p := &r.Phrases[i]
		// A phrase can have both: a city that is none, and a category of a visit.
		var missing, visited, notes []string
		for _, id := range p.ConditionIDs {
			switch {
			case unknown[id] == "":
			case ofAVisit(rule, id):
				visited = append(visited, values(rule, id)...)
			default:
				missing = append(missing, values(rule, id)...)
			}
		}
		if len(missing) > 0 {
			notes = append(notes, "Katalogda böyle bir değer yok: "+strings.Join(missing, ", ")+".")
		}
		if len(visited) > 0 {
			notes = append(notes, "Ziyaretlerin kategorisi kayıtlı değil: "+strings.Join(visited, ", ")+".")
		}
		if len(notes) > 0 {
			p.Verdict, p.Note = Unclear, strings.Join(notes, " ")
		}
		p.ConditionIDs = slices.DeleteFunc(p.ConditionIDs, func(id string) bool { return unknown[id] != "" })
	}
}

// askAboutPeople is for a phrase that says who gets the message and was called a
// part of the offer, of the tone or of the channels: the rule goes without it,
// to more people than were meant. The model says of such a phrase that it is
// mapped, so nothing else asks. It is done again whenever the rule changes:
// "gold üyelere %20" is in order while the rule has only gold members. When it
// gets to have only them, the question is answered.
func (r *Reading) askAboutPeople() {
	for i, p := range r.Phrases {
		if p.Resolution == Dropped {
			continue
		}
		if p.Verdict == Unclear && strings.HasPrefix(p.Note, namesPeople(p)) {
			p.Verdict, p.Note = Mapped, ""
		}
		if peopleIn(*r, p) == certainly {
			p.Verdict, p.Note = Unclear, saysWho(p, r.Offer)
		}
		r.Phrases[i] = p
	}
}

// mayNameOthers returns a warning for each phrase that may say who gets the
// message, and that was called something else.
func (r Reading) mayNameOthers() (told []Warning) {
	for _, p := range r.Phrases {
		if peopleIn(r, p) == perhaps {
			told = append(told, mayNameSomebody(p))
		}
	}
	return told
}

// inTurkish is what a phrase was called that is not about the audience.
var inTurkish = map[string]string{RoleOffer: "teklif", RoleTone: "dil", RoleChannel: "kanal"}

// mayNameSomebody is the warning about such a phrase.
func mayNameSomebody(p Phrase) Warning {
	return Warning{Kind: PeopleElsewhere, Value: p.Text,
		Text: fmt.Sprintf("“%s” %s sayıldı. Kime gideceğini söylüyorsa kuralda da olmalı.", p.Text, inTurkish[p.Role])}
}

// namesPeople is how the note begins of a phrase that was called something else
// and says who gets the message.
func namesPeople(p Phrase) string {
	return fmt.Sprintf("Bu ifade %s sayılmıştı, ama kime gideceğini söylüyor.", inTurkish[p.Role])
}

// saysWho is what a person is told about such a phrase.
func saysWho(p Phrase, offer Offer) string {
	note := namesPeople(p)
	if p.Role == RoleOffer && offer.Discount != "" {
		note += " Onsuz devam ederseniz sözleri metne girmez; teklifteki indirim kalır ve kitledeki herkese yazılır."
	}
	return note
}

// clonePhrases copies phrases so that changing the ids of one does not
// change the answer it came from.
func clonePhrases(phrases []Phrase) []Phrase {
	out := make([]Phrase, len(phrases))
	for i, p := range phrases {
		p.ConditionIDs = slices.Clone(p.ConditionIDs)
		if p.ConditionIDs == nil {
			p.ConditionIDs = []string{}
		}
		out[i] = p
	}
	return out
}

// without returns a segment without some of its conditions, and without a
// rule when none is left. That is never everyone: it is a filter that does
// not say yet what it filters by.
func without(s segment.Segment, drop func(id string) bool) segment.Segment {
	if s.Rule == nil {
		return s
	}
	kept := slices.DeleteFunc(slices.Clone(s.Rule.Conditions), func(c segment.Condition) bool { return drop(c.ID) })
	if len(kept) == 0 {
		return segment.Segment{Scope: s.Scope}
	}
	return segment.Segment{Scope: s.Scope, Rule: &segment.Rule{Match: s.Rule.Match, Conditions: kept}}
}

// values returns the words of a condition that the catalogue does not have,
// or that nothing in the data has.
func values(r *segment.Rule, id string) []string {
	var out []string
	for _, c := range r.Conditions {
		if c.ID != id {
			continue
		}
		for _, v := range c.Values {
			if _, ok := catalog.Resolve(c.Field, v); !ok {
				out = append(out, v)
			}
		}
		if _, ok := catalog.Resolve(catalog.Category, c.Category); c.Category != "" && (!ok || ofAVisit(r, id)) {
			out = append(out, c.Category)
		}
	}
	return out
}

// ofAVisit says whether a condition asks for the category of a visit, which
// is not stored.
func ofAVisit(r *segment.Rule, id string) bool {
	return r != nil && slices.ContainsFunc(r.Conditions, func(c segment.Condition) bool {
		return c.ID == id && c.Type == segment.Event && c.Event == segment.Visit && c.Category != ""
	})
}
