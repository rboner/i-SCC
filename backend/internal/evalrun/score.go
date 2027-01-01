// Package evalrun measures the model with the cases of internal/eval. Every
// brief is read three times, past the stored answers, and scored by the code:
// by the customers a rule selects, and by the words that were marked. The
// texts are held against the offer that is written down for the brief.
//
// A run with the mock shows that this works and says nothing about Claude.
package evalrun

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/eval"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Class is what one reading of a brief came to.
type Class string

const (
	// Of a brief that can be answered.
	RightPeople  Class = "right_people"
	WrongPeople  Class = "wrong_people"
	NeedlessMark Class = "needless_mark"
	// Of a brief with a part that has to be marked.
	RightMark Class = "right_mark"
	// WrongVerdict: the right words are marked, as unsupported where they are
	// unclear or the other way round. It stops the campaign all the same, and
	// tells the marketer something wrong about why.
	WrongVerdict Class = "wrong_verdict"
	WrongMark    Class = "wrong_mark"
	Missed       Class = "missed"
	// Of both: a refusal, an answer that could not be used, or none at all.
	OtherFailure Class = "other_failure"
)

// Right says whether a class is the one that is wanted.
func (c Class) Right() bool { return c == RightPeople || c == RightMark }

// Score is one reading of one brief.
type Score struct {
	Class Class `json:"class"`
	// Channels are those of the reading when they are not those of the case.
	// They are told and not scored: section 14 of the plan scores the people.
	Channels []string `json:"channels,omitempty"`
	// Selected are the customers of the rule, when there is one.
	Selected []int64 `json:"selected,omitempty"`
	// Marked are the phrases that were marked, each with its verdict.
	Marked []Mark `json:"marked,omitempty"`
	// OtherRule says that the right people were selected by a rule that is
	// not the one written by hand. Somebody has to read it.
	OtherRule bool `json:"other_rule,omitempty"`
	// Rule is the rule in words, for whoever reads the report.
	Rule string `json:"rule,omitempty"`
	// Warnings are counted and are no needless marks.
	Warnings int    `json:"warnings"`
	Why      string `json:"why,omitempty"`
}

// Mark is a phrase about the audience that the model did not turn into a
// condition.
type Mark struct {
	Text    string `json:"text"`
	Verdict string `json:"verdict"`
}

// sameAs says whether two readings came to the same: the same customers and
// the same marks. The JSON is not compared, since two rules can mean the same.
func (s Score) sameAs(o Score) bool {
	// A reading that came to nothing has no people and no marks: what went wrong is
	// all there is to compare.
	return s.Class == o.Class && (s.Class != OtherFailure || s.Why == o.Why) &&
		slices.Equal(s.Selected, o.Selected) && slices.Equal(texts(s.Marked), texts(o.Marked))
}

func texts(marks []Mark) []string {
	out := make([]string, len(marks))
	for i, m := range marks {
		out[i] = m.Text
	}
	return out
}

// People runs a rule against the customers of the cases.
type People func(ctx context.Context, s segment.Segment) ([]int64, error)

// score compares a reading with what its brief wants.
func score(ctx context.Context, b eval.Brief, r audience.Result, people People) (Score, error) {
	s := Score{Warnings: len(r.Reading.Warnings), Why: strings.Join(r.Problems, "; ")}
	switch r.Outcome {
	case audience.Refused, audience.Unusable, audience.Failed:
		s.Class = OtherFailure
		if s.Why == "" {
			s.Why = strings.TrimSpace(string(r.Outcome) + " " + r.Refused)
		}
		return s, nil
	}
	for _, p := range audience.Open(r.Reading.Phrases, r.Reading.Segment) {
		s.Marked = append(s.Marked, Mark{p.Text, p.Verdict})
	}
	slices.SortFunc(s.Marked, func(a, b Mark) int { return strings.Compare(a.Text, b.Text) })
	if r.Reading.Segment.Scope == segment.Everyone || r.Reading.Segment.Rule != nil {
		s.Rule = segment.Sentence(r.Reading.Segment, eval.AsOf)
		// Also for a brief whose people are not scored: three readings with
		// the same marks and other customers are not the same.
		var err error
		if s.Selected, err = people(ctx, r.Reading.Segment); err != nil {
			return s, err
		}
	}
	if !slices.Equal(slices.Sorted(slices.Values(r.Reading.Channels)), slices.Sorted(slices.Values(b.Channels))) {
		s.Channels = r.Reading.Channels
	}

	if b.Table == eval.Flagged {
		s.classifyMarks(b)
	} else {
		s.classifyPeople(b, r.Reading.Segment)
	}
	return s, nil
}

// classifyMarks is for a brief with a part that has to be marked.
func (s *Score) classifyMarks(b eval.Brief) {
	// A mark is on the right words when it holds what cannot be used and
	// does not go beyond the stretch around it.
	at := slices.IndexFunc(s.Marked, func(m Mark) bool {
		return audience.Contains(m.Text, b.Flag.Core) && audience.Contains(b.Flag.Within, m.Text)
	})
	switch {
	case at >= 0 && slices.Contains(b.Flag.Verdicts, s.Marked[at].Verdict):
		s.Class = RightMark
	case at >= 0:
		s.Class, s.Why = WrongVerdict, fmt.Sprintf("want %s", strings.Join(b.Flag.Verdicts, " or "))
	case len(s.Marked) > 0:
		s.Class = WrongMark
	default:
		s.Class = Missed
	}
}

// classifyPeople is for a brief whose audience can be written as a rule.
func (s *Score) classifyPeople(b eval.Brief, selected segment.Segment) {
	needless := slices.DeleteFunc(slices.Clone(s.Marked), func(m Mark) bool { return b.Tolerated != "" && audience.Contains(b.Tolerated, m.Text) })
	if len(needless) > 0 {
		s.Class = NeedlessMark
		return
	}
	if s.Rule == "" {
		s.Class, s.Why = OtherFailure, "no rule, and nothing marked"
		return
	}
	s.Class = WrongPeople
	if slices.Equal(s.Selected, b.Customers) {
		s.Class, s.OtherRule = RightPeople, !sameRule(selected, *b.Reference)
	}
}

// sameRule says whether two segments have the same conditions, whatever their
// ids and their order.
func sameRule(a, b segment.Segment) bool {
	says := func(s segment.Segment) []string {
		checked, _ := segment.Check(s)
		out := []string{string(checked.Scope)}
		if checked.Rule == nil {
			return out
		}
		for _, c := range checked.Rule.Conditions {
			c.ID, c.WindowAssumed = "", false
			c.Values = slices.Sorted(slices.Values(c.Values))
			if c.MinCount != nil && *c.MinCount == 1 {
				c.MinCount = nil // once is what nothing means
			}
			encoded, err := json.Marshal(c)
			if err != nil {
				panic(err) // strings and numbers always encode
			}
			out = append(out, string(encoded))
		}
		slices.Sort(out[1:])
		if len(checked.Rule.Conditions) > 1 {
			out = append(out, string(checked.Rule.Match))
		}
		return out
	}
	return slices.Equal(says(a), says(b))
}
