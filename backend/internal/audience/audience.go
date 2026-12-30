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

// notMapped says whether the model said of a phrase that it cannot be used
// as it is.
func notMapped(p Phrase) bool { return p.Verdict == Unsupported || p.Verdict == Unclear }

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
