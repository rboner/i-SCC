// Package audience reads a brief with Claude and turns what it says about
// the audience into a rule. The model only proposes: everything it writes is
// checked here, and what the checks cannot decide is put before a person.
//
// What the checks cannot see is a phrase that was put onto the wrong
// condition. The rule in words, the list of phrases and the numbers are
// shown for that, and the eval measures it.
package audience

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Phrase is a stretch of the brief and what the model made of it.
type Phrase struct {
	// Text is copied from the brief.
	Text         string   `json:"source_phrase"`
	Role         string   `json:"role"`
	Note         string   `json:"note"`
	ConditionIDs []string `json:"condition_ids"`
	Verdict      string   `json:"verdict"`
	// Resolution is what a person decided about a phrase that was open. The
	// model never writes it.
	Resolution string `json:"resolution,omitempty"`
}

// Dropped is the resolution "go on without this phrase".
const Dropped = "dropped"

// Offer is what the brief offers, in its own words. Each part may be empty.
type Offer struct {
	Discount string `json:"discount"`
	Code     string `json:"code"`
	Ends     string `json:"ends"`
}

// Warning is something a person has to have seen before the campaign goes
// out. It stops nothing by itself.
type Warning struct {
	Kind string `json:"kind"`
	// ConditionID names the condition the warning is about, when it is about one.
	ConditionID string `json:"condition_id,omitempty"`
	// Value is the stretch of the brief, the number or the offer it is about.
	Value string `json:"value,omitempty"`
	// Text says it in Turkish.
	Text string `json:"text"`
}

// The kinds of a warning.
const (
	UnusedText    = "unused_text"    // a part of the brief that no phrase takes
	OtherText     = "other_text"     // a phrase that is about none of the known things
	AssumedWindow = "assumed_window" // the brief names no window
	AssumedNumber = "assumed_number" // a number the phrases of its condition do not say
	OfferMissing  = "offer_missing"  // the brief has it, the offer does not
	OfferInvented = "offer_invented" // the offer has it, the brief does not
	CartPair      = "cart_pair"      // two events that look like an abandoned cart
	// PeopleElsewhere: a phrase of the offer, the tone or the channels that may name people.
	PeopleElsewhere = "people_elsewhere"
)

// Reading is what a brief says, once it has been checked.
type Reading struct {
	Phrases []Phrase `json:"criteria"`
	// Segment has no rule while no phrase about the audience is mapped.
	Segment  segment.Segment `json:"segment"`
	Channels []string        `json:"channels"`
	Offer    Offer           `json:"offer"`
	Warnings []Warning       `json:"warnings"`
}

// Open returns the phrases that somebody still has to decide about: the ones
// the model could not map and nobody dropped, and the mapped ones that point
// to a condition the rule does not have any more. A phrase that could not be
// mapped is open whatever its role is: only a phrase about the audience can
// fail to be mapped, so with another role the role is the mistake. A mapped
// one that names a city, a tier or "VIP" as a part of the offer, of the tone or of
// the channels has been made unclear by check, unless the rule selects them.
func Open(phrases []Phrase, s segment.Segment) []Phrase {
	has := conditionIDs(s)
	var open []Phrase
	for _, p := range phrases {
		if p.Resolution == Dropped || p.Role != RoleAudience && !notMapped(p) {
			continue
		}
		gone := slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return !has[id] })
		if p.Verdict != Mapped || gone {
			open = append(open, p)
		}
	}
	return open
}

// notMapped says whether the model said of a phrase that it cannot be used
// as it is.
func notMapped(p Phrase) bool { return p.Verdict == Unsupported || p.Verdict == Unclear }

// conditionIDs returns the ids a phrase may point to.
func conditionIDs(s segment.Segment) map[string]bool {
	ids := map[string]bool{}
	if s.Scope == segment.Everyone {
		ids[EveryoneID] = true
	}
	if s.Rule != nil {
		for _, c := range s.Rule.Conditions {
			ids[c.ID] = true
		}
	}
	return ids
}

// answer is what the model writes.
type answer struct {
	Criteria []Phrase      `json:"criteria"`
	Scope    segment.Scope `json:"scope"`
	Rule     *segment.Rule `json:"rule"`
	Channels []string      `json:"channels"`
	Offer    Offer         `json:"offer"`
}

// decode reads the JSON of an answer. A field that the schema does not have
// is an error: nothing the model writes is passed over without a word.
func decode(text string) (answer, error) {
	var a answer
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&a); err != nil {
		return a, fmt.Errorf("the answer is not the JSON that was asked for: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return a, errors.New("the answer holds more than one JSON value")
	}
	for i := range a.Criteria {
		a.Criteria[i].Resolution = "" // a decision of a person, and never the model's
	}
	return withoutGuesses(a), nil
}

// withoutGuesses takes out what an open phrase only would mean. A model that
// is honest about a phrase may still point to the condition it has in mind.
// That is no mistake to send back: a person decides about the phrase, and
// until then nothing of it is used.
func withoutGuesses(a answer) answer {
	guessed, asked := map[string]bool{}, map[string]bool{}
	a.Criteria = clonePhrases(a.Criteria)
	for i, p := range a.Criteria {
		ids := asked
		if p.Role == RoleAudience && notMapped(p) {
			ids, a.Criteria[i].ConditionIDs = guessed, []string{}
		}
		for _, id := range p.ConditionIDs {
			ids[id] = true
		}
	}
	only := func(id string) bool { return guessed[id] && !asked[id] }
	if a.Scope == segment.Everyone && a.Rule == nil && only(EveryoneID) {
		a.Scope = segment.Filtered
	}
	a.Rule = without(segment.Segment{Scope: a.Scope, Rule: a.Rule}, only).Rule
	return a
}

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
	var faults []Fault
	fault := func(code string, phrase int, condition, format string, args ...any) {
		faults = append(faults, Fault{Code: code, Phrase: phrase, Condition: condition, Message: fmt.Sprintf(format, args...)})
	}
	r := Reading{Phrases: clonePhrases(a.Criteria), Segment: segment.Segment{Scope: a.Scope, Rule: a.Rule}, Offer: a.Offer, Warnings: []Warning{}}
	for _, channel := range []string{broker.SMS, broker.Email} {
		if slices.Contains(a.Channels, channel) {
			r.Channels = append(r.Channels, channel)
		}
	}

	// 2. The rule against the catalogue. No rule at all is an answer, and
	// what it means depends on the phrases.
	unknown := map[string]string{}
	if a.Scope != segment.Filtered || a.Rule != nil {
		checked, problems := segment.Check(r.Segment)
		for _, p := range problems {
			if p.Kind == segment.UnknownValue {
				unknown[p.ConditionID] = p.Message
				continue
			}
			fault(badRule, -1, p.ConditionID, "the rule: %s", p)
		}
		r.Segment = checked
	}

	// 3. Every phrase stands in the brief.
	text := spell(brief)
	for i, p := range a.Criteria {
		if text.find(spell(p.Text), 0) < 0 {
			fault(notInBrief, i, "", "criteria[%d]: %q does not stand in the brief letter by letter", i, p.Text)
		}
	}

	// 4. A phrase about the audience stands behind every condition.
	has := conditionIDs(segment.Segment{Scope: a.Scope, Rule: a.Rule})
	pointed := map[string]int{}
	for _, p := range a.Criteria {
		if p.Role == RoleAudience {
			for _, id := range p.ConditionIDs {
				pointed[id]++
			}
		}
	}
	if a.Rule != nil {
		for _, c := range a.Rule.Conditions {
			if pointed[c.ID] == 0 {
				fault(noPhrase, -1, c.ID, "the condition %q: no audience phrase points to it", c.ID)
			}
		}
	}

	// 5. A mapped phrase about the audience points to a condition, and no
	// other phrase does.
	for i, p := range a.Criteria {
		if p.Role != RoleAudience || p.Verdict != Mapped {
			if len(p.ConditionIDs) > 0 {
				fault(needlessID, i, "", "criteria[%d]: %q is not a mapped audience phrase, so its condition_ids must be empty", i, p.Text)
			}
			continue
		}
		if len(p.ConditionIDs) == 0 {
			fault(noCondition, i, "", "criteria[%d]: %q is a mapped audience phrase and points to no condition", i, p.Text)
		}
		for _, id := range p.ConditionIDs {
			if !has[id] {
				fault(unknownID, i, "", "criteria[%d]: %q points to %q, which is no condition of the rule", i, p.Text, id)
			}
		}
	}
	if a.Scope == segment.Everyone && pointed[EveryoneID] != 1 {
		fault(everyonePhrases, -1, "", "the scope is everyone, so exactly one audience phrase must point to %q, and %d do", EveryoneID, pointed[EveryoneID])
	}
	if len(faults) > 0 {
		return r, faults
	}

	// A value that the catalogue does not have is not sent back: asked
	// again, the model could turn an invented value into a real one, and
	// nobody would know. The phrase becomes unclear, and a person decides.
	if len(unknown) > 0 {
		r.Segment = without(r.Segment, func(id string) bool { return unknown[id] != "" })
		for i := range r.Phrases {
			p := &r.Phrases[i]
			var missing []string
			note := "Katalogda böyle bir değer yok: "
			for _, id := range p.ConditionIDs {
				if unknown[id] != "" {
					missing = append(missing, values(a.Rule, id)...)
				}
				if ofAVisit(a.Rule, id) {
					note = "Ziyaretlerin kategorisi kayıtlı değil: "
				}
			}
			if missing != nil {
				p.Verdict, p.Note = Unclear, note+strings.Join(missing, ", ")+"."
			}
			p.ConditionIDs = slices.DeleteFunc(p.ConditionIDs, func(id string) bool { return unknown[id] != "" })
		}
	}
	// Who gets the message, called a part of the offer, of the tone or of the
	// channels: the rule goes without it, to more people than were meant. The
	// model says of such a phrase that it is mapped, so nothing else asks.
	for i := range r.Phrases {
		p := &r.Phrases[i]
		what := map[string]string{RoleOffer: "teklif", RoleTone: "dil", RoleChannel: "kanal"}[p.Role]
		switch peopleIn(r, *p) {
		case certainly:
			p.Verdict, p.Note = Unclear, fmt.Sprintf("Bu ifade %s sayılmıştı, ama kime gideceğini söylüyor.", what)
			if p.Role == RoleOffer && r.Offer.Discount != "" {
				p.Note += " Onsuz devam ederseniz sözleri metne girmez; teklifteki indirim kalır ve kitledeki herkese yazılır."
			}
		case perhaps:
			r.Warnings = append(r.Warnings, Warning{Kind: PeopleElsewhere, Value: p.Text,
				Text: fmt.Sprintf("“%s” %s sayıldı ve kurala girmedi. Kime gideceğini söylüyorsa brief'i değiştirin.", p.Text, what)})
		}
	}
	r.Warnings = append(r.Warnings, warnings(r, brief)...)
	return r, nil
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

// ofAVisit says whether a condition asks for the category of a visit, which
// is not stored.
func ofAVisit(r *segment.Rule, id string) bool {
	return r != nil && slices.ContainsFunc(r.Conditions, func(c segment.Condition) bool {
		return c.ID == id && c.Type == segment.Event && c.Event == segment.Visit && c.Category != ""
	})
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
