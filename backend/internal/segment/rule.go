// Package segment holds the language in which an audience is described: the
// rule a model or a marketer writes, the check that it says only what the
// catalogue knows, the SQL that selects its customers, and the Turkish
// sentence a marketer reads before approving it.
//
// The language has one level. The conditions of a rule are joined by one
// "all" or one "any", and there are no groups inside groups. "İstanbul or
// Ankara" is one condition with two values. Consent cannot be expressed in
// it: who may be written to is decided elsewhere, by the view channel_reach.
package segment

import (
	"fmt"
	"slices"

	"github.com/rboner/i-SCC/backend/internal/catalog"
)

// Scope says whether the audience is selected by a rule or is everyone.
// "Everyone" is a scope of its own, so that it can never come about by
// accident, as the result of a rule that lost its last condition.
type Scope string

const (
	Filtered Scope = "filtered"
	Everyone Scope = "everyone"
)

// Match says how the conditions of a rule are joined.
type Match string

const (
	All Match = "all"
	Any Match = "any"
)

// The types of a condition.
const (
	Attribute     = "attribute"
	Number        = "number"
	Event         = "event"
	CartAbandoned = "cart_abandoned"
)

// The operators, by the type of condition that takes them.
const (
	In          = "in"           // attribute
	NotIn       = "not_in"       // attribute
	AtLeast     = "at_least"     // number, bound included
	AtMost      = "at_most"      // number, bound included
	MoreThan    = "more_than"    // number, bound left out
	LessThan    = "less_than"    // number, bound left out
	Happened    = "happened"     // event
	NotHappened = "not_happened" // event
)

// The fields of a number condition. Those of an attribute condition are the
// catalogue's: city, language and loyalty_tier.
const (
	Age           = "age"
	LifetimeSpend = "lifetime_spend_try"
)

// The types of an event.
const (
	Visit    = "visit"
	CartAdd  = "cart_add"
	Purchase = "purchase"
)

// Limits of a rule.
const (
	// MaxConditions is the most conditions one rule may have.
	MaxConditions = 15
	// DefaultWindowDays is written into a condition that names no window, and
	// the condition is then marked as assumed.
	DefaultWindowDays = 30
	// MaxWindowDays keeps a window inside what a year of events can answer.
	MaxWindowDays = 365
	// MaxAge and MaxCount only keep nonsense out.
	MaxAge   = 120
	MaxCount = 1000
)

// Segment says who a campaign is for.
type Segment struct {
	Scope Scope `json:"scope"`
	// Rule is nil when Scope is Everyone.
	Rule *Rule `json:"rule"`
}

// Rule is a list of conditions and the one word that joins them.
type Rule struct {
	Match      Match       `json:"match"`
	Conditions []Condition `json:"conditions"`
}

// Condition is one condition of a rule. Which fields are used depends on
// Type; Check refuses a field that the type does not have.
type Condition struct {
	// ID names the condition inside its rule. The phrases of a brief point to
	// conditions by it.
	ID   string `json:"id"`
	Type string `json:"type"`

	// Field: for an attribute city, language or loyalty_tier; for a number
	// age or lifetime_spend_try.
	Field string `json:"field,omitempty"`
	// Operator: in or not_in, at_least, at_most, more_than or less_than,
	// happened or not_happened.
	Operator string `json:"operator,omitempty"`
	// Values of an attribute condition, from the catalogue.
	Values []string `json:"values,omitempty"`
	// Value of a number condition: whole years, or whole lira.
	Value *int64 `json:"value,omitempty"`

	// Event: visit, cart_add or purchase.
	Event string `json:"event,omitempty"`
	// WithinDays is the window of an event or cart_abandoned condition: the
	// last N days before the moment the audience is counted for.
	WithinDays *int `json:"within_days,omitempty"`
	// WindowAssumed is set by Check, never by the writer of the rule: the
	// rule named no window, and DefaultWindowDays was written for it.
	WindowAssumed bool `json:"window_assumed,omitempty"`
	// MinCount is the least number of events, for "happened" only. Nil means one.
	MinCount *int `json:"min_count,omitempty"`
	// Category narrows a cart_add or a purchase to one category of the
	// catalogue. A visit has none.
	Category string `json:"category,omitempty"`
}

// The kinds of a problem.
const (
	// UnknownValue: a value that the catalogue does not have, or that the
	// data does not have, such as the category of a visit. Such a
	// condition is not repaired by asking the model again, which could turn
	// an invented value into a real one without anyone noticing. The phrase
	// that points to the condition becomes unclear instead.
	UnknownValue = "unknown_value"
	// Invalid: everything else that makes a rule unusable.
	Invalid = "invalid"
)

// Problem is one reason why a segment cannot be used.
type Problem struct {
	// ConditionID is empty when the problem is about the segment as a whole.
	ConditionID string
	Kind        string
	Message     string
}

func (p Problem) String() string {
	if p.ConditionID == "" {
		return p.Kind + ": " + p.Message
	}
	return p.Kind + ": condition " + p.ConditionID + ": " + p.Message
}

// Check returns the segment in the form the rest of the code works with, and
// what is wrong with it. In that form every catalogue value has its one
// spelling, and an event condition without a window has the default window
// and the mark that says so. The segment is usable only when no problem is
// returned. The argument is not changed.
func Check(s Segment) (Segment, []Problem) {
	var problems []Problem
	bad := func(id, kind, format string, args ...any) {
		problems = append(problems, Problem{ConditionID: id, Kind: kind, Message: fmt.Sprintf(format, args...)})
	}

	switch s.Scope {
	case Everyone:
		if s.Rule != nil {
			bad("", Invalid, "the scope is everyone, but there is a rule")
		}
		return Segment{Scope: Everyone}, problems
	case Filtered:
	default:
		bad("", Invalid, "unknown scope %q", s.Scope)
		return s, problems
	}
	// A filter without conditions would select everyone without anyone
	// having asked for everyone.
	if s.Rule == nil || len(s.Rule.Conditions) == 0 {
		bad("", Invalid, "the scope is filtered, but the rule has no condition")
		return s, problems
	}
	if s.Rule.Match != All && s.Rule.Match != Any {
		bad("", Invalid, "unknown match %q", s.Rule.Match)
	}
	if n := len(s.Rule.Conditions); n > MaxConditions {
		bad("", Invalid, "%d conditions, the most is %d", n, MaxConditions)
	}

	out := Rule{Match: s.Rule.Match, Conditions: make([]Condition, 0, len(s.Rule.Conditions))}
	seen := map[string]bool{}
	for _, c := range s.Rule.Conditions {
		if c.ID == "" {
			bad("", Invalid, "a condition has no id")
		} else if seen[c.ID] {
			bad(c.ID, Invalid, "the id is used twice")
		}
		seen[c.ID] = true
		out.Conditions = append(out.Conditions, checkCondition(c, bad))
	}
	return Segment{Scope: Filtered, Rule: &out}, problems
}

// report takes one thing that is wrong with a condition.
type report func(id, kind, format string, args ...any)

// checkCondition reports what is wrong with one condition and returns it with
// the catalogue's spelling of its values and with its window filled in.
func checkCondition(c Condition, bad report) Condition {
	switch c.Type {
	case Attribute:
		return checkAttribute(c, bad)
	case Number:
		return checkNumber(c, bad)
	case Event:
		return checkEvent(c, bad)
	case CartAbandoned:
		return checkCart(c, bad)
	}
	bad(c.ID, Invalid, "unknown type %q", c.Type)
	return c
}

// unused returns a check for what the type of a condition does not have. It must
// be empty: a field that is silently ignored would let a rule say more than is
// applied.
func (c Condition) unused(bad report) func(name string, set bool) {
	return func(name string, set bool) {
		if set {
			bad(c.ID, Invalid, "a condition of type %q has no %s", c.Type, name)
		}
	}
}

func checkAttribute(c Condition, bad report) Condition {
	unused := c.unused(bad)
	unused("value", c.Value != nil)
	unused("event", c.Event != "")
	unused("within_days", c.WithinDays != nil || c.WindowAssumed)
	unused("min_count", c.MinCount != nil)
	unused("category", c.Category != "")
	if c.Field != catalog.City && c.Field != catalog.Language && c.Field != catalog.LoyaltyTier {
		bad(c.ID, Invalid, "unknown attribute %q", c.Field)
		return c
	}
	if c.Operator != In && c.Operator != NotIn {
		bad(c.ID, Invalid, "an attribute takes in or not_in, not %q", c.Operator)
	}
	if len(c.Values) == 0 {
		bad(c.ID, Invalid, "no value")
	}
	var values []string
	for _, raw := range c.Values {
		value, ok := catalog.Resolve(c.Field, raw)
		if !ok {
			bad(c.ID, UnknownValue, "%q is not a %s of the catalogue", raw, c.Field)
			continue
		}
		if !slices.Contains(values, value) {
			values = append(values, value)
		}
	}
	c.Values = values
	return c
}

// comparisons are the operators of a number in SQL. "More than 10,000 lira" is
// not "at least 10,001": somebody has spent 10,000.50.
var comparisons = map[string]string{AtLeast: " >= ", AtMost: " <= ", MoreThan: " > ", LessThan: " < "}

func checkNumber(c Condition, bad report) Condition {
	unused := c.unused(bad)
	unused("values", len(c.Values) != 0)
	unused("event", c.Event != "")
	unused("within_days", c.WithinDays != nil || c.WindowAssumed)
	unused("min_count", c.MinCount != nil)
	unused("category", c.Category != "")
	if comparisons[c.Operator] == "" {
		bad(c.ID, Invalid, "a number takes at_least, at_most, more_than or less_than, not %q", c.Operator)
	}
	switch {
	case c.Field != Age && c.Field != LifetimeSpend:
		bad(c.ID, Invalid, "unknown number %q", c.Field)
	case c.Value == nil:
		bad(c.ID, Invalid, "no value")
	case *c.Value < 0:
		bad(c.ID, Invalid, "the value %d is below zero", *c.Value)
	case c.Field == Age && *c.Value > MaxAge:
		bad(c.ID, Invalid, "the age %d is above %d", *c.Value, MaxAge)
	}
	return c
}

func checkEvent(c Condition, bad report) Condition {
	unused := c.unused(bad)
	unused("field", c.Field != "")
	unused("values", len(c.Values) != 0)
	unused("value", c.Value != nil)
	if c.Event != Visit && c.Event != CartAdd && c.Event != Purchase {
		bad(c.ID, Invalid, "unknown event %q", c.Event)
	}
	switch c.Operator {
	case Happened:
		if c.MinCount != nil && (*c.MinCount < 1 || *c.MinCount > MaxCount) {
			bad(c.ID, Invalid, "min_count %d is not between 1 and %d", *c.MinCount, MaxCount)
		}
	case NotHappened:
		// "Not at least three times" is not something a brief says, and
		// it would not mean "never".
		unused("min_count with not_happened", c.MinCount != nil)
	default:
		bad(c.ID, Invalid, "an event takes happened or not_happened, not %q", c.Operator)
	}
	if c.Event == Visit && c.Category != "" {
		// "Never" with a category that no visit has would be everybody.
		bad(c.ID, UnknownValue, "a visit is stored without a category, so there is none that is %q", c.Category)
	} else if c.Category != "" {
		category, ok := catalog.Resolve(catalog.Category, c.Category)
		if !ok {
			bad(c.ID, UnknownValue, "%q is not a category of the catalogue", c.Category)
		} else {
			c.Category = category
		}
	}
	c = checkWindow(c, bad)
	return c
}

func checkCart(c Condition, bad report) Condition {
	unused := c.unused(bad)
	unused("field", c.Field != "")
	unused("operator", c.Operator != "")
	unused("values", len(c.Values) != 0)
	unused("value", c.Value != nil)
	unused("event", c.Event != "")
	unused("min_count", c.MinCount != nil)
	// An abandoned cart has no category: the purchase that ends it may be
	// of anything.
	unused("category", c.Category != "")
	c = checkWindow(c, bad)
	return c
}

// checkWindow fills in the window of a condition that names none and marks
// it, and refuses a window that is not a number of days in range. The mark
// stays on a condition that is checked again, so that a stored rule still
// says which window nobody asked for; with any other window it is a lie.
func checkWindow(c Condition, bad report) Condition {
	if c.WithinDays == nil {
		days := DefaultWindowDays
		c.WithinDays = &days
		c.WindowAssumed = true
		return c
	}
	if c.WindowAssumed && *c.WithinDays != DefaultWindowDays {
		bad(c.ID, Invalid, "window_assumed is set, but the window is %d days and not the default", *c.WithinDays)
	}
	if *c.WithinDays < 1 || *c.WithinDays > MaxWindowDays {
		bad(c.ID, Invalid, "within_days %d is not between 1 and %d", *c.WithinDays, MaxWindowDays)
	}
	return c
}

// HasCartPair reports a rule that joins "added to the cart" and "did not buy"
// with "all". That pair looks like cart_abandoned and selects other people:
// a customer who bought twenty days ago and filled the cart again ten days
// ago has an abandoned cart, and is not in the pair. The caller warns; the
// pair is not wrong when the brief names a window of its own for the
// purchase.
func HasCartPair(r *Rule) bool { return CartPairDays(r) > 0 }

// CartPairDays returns the window of the purchase in such a pair: whoever
// bought in that many days is not in it, whatever they did afterwards. It is
// 0 when the rule has no pair.
func CartPairDays(r *Rule) int {
	if r == nil || r.Match != All {
		return 0
	}
	added, days := false, 0
	for _, c := range r.Conditions {
		if c.Type != Event {
			continue
		}
		added = added || (c.Event == CartAdd && c.Operator == Happened)
		if c.Event == Purchase && c.Operator == NotHappened {
			// Of two windows the longer one leaves out more people.
			window := DefaultWindowDays
			if c.WithinDays != nil {
				window = *c.WithinDays
			}
			days = max(days, window)
		}
	}
	if !added {
		return 0
	}
	return days
}
