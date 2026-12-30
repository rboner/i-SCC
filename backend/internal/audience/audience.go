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

// Open returns the phrases about the audience that somebody still has to
// decide about: the ones the model could not map and nobody dropped, and
// the mapped ones that point to a condition the rule does not have any more.
func Open(phrases []Phrase, s segment.Segment) []Phrase {
	has := conditionIDs(s)
	var open []Phrase
	for _, p := range phrases {
		if p.Role != RoleAudience || p.Resolution == Dropped {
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
	return a, nil
}
