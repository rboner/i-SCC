package audience

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/llm"
)

// written is an answer as the model writes it, built from the parts a test
// is about.
func written(t *testing.T, scope, rule string, phrases ...Phrase) answer {
	t.Helper()
	for i := range phrases {
		if phrases[i].Verdict == "" {
			phrases[i].Verdict = Mapped
		}
		if phrases[i].Role == "" {
			phrases[i].Role = RoleAudience
		}
		if phrases[i].ConditionIDs == nil {
			phrases[i].ConditionIDs = []string{}
		}
	}
	criteria, err := json.Marshal(phrases)
	if err != nil {
		t.Fatal(err)
	}
	a, err := decode(`{"criteria":` + string(criteria) + `,"scope":"` + scope + `","rule":` + rule + `,"channels":["email","sms"],"offer":{"discount":null,"code":null,"ends":null}}`)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func all(conditions ...string) string {
	return `{"match":"all","conditions":[` + strings.Join(conditions, ",") + `]}`
}

const (
	konya   = `{"id":"c1","type":"attribute","field":"city","operator":"in","values":["Konya"]}`
	silver  = `{"id":"c2","type":"attribute","field":"loyalty_tier","operator":"in","values":["silver"]}`
	bought  = `{"id":"c3","type":"event","event":"purchase","operator":"happened","within_days":20,"min_count":3,"category":null}`
	notSoon = `{"id":"c4","type":"event","event":"purchase","operator":"not_happened","within_days":null,"min_count":null,"category":null}`
)

func p(text string, ids ...string) Phrase { return Phrase{Text: text, ConditionIDs: ids} }

func codesOf(faults []Fault) []string {
	var out []string
	for _, f := range faults {
		out = append(out, f.Code)
	}
	return out
}

func kinds(warnings []Warning) []string {
	var out []string
	for _, w := range warnings {
		out = append(out, w.Kind)
	}
	return out
}

// script is a model that gives its answers in order. An answer is a text,
// an llm.Answer that ended some other way, or an error.
type script struct {
	t       *testing.T
	answers []any
	asked   []llm.Request
}

func (s *script) Ask(_ context.Context, r llm.Request) (llm.Answer, error) {
	s.t.Helper()
	s.asked = append(s.asked, r)
	if len(s.answers) < len(s.asked) {
		s.t.Fatalf("call %d, and the script has %d answers", len(s.asked), len(s.answers))
	}
	switch a := s.answers[len(s.asked)-1].(type) {
	case string:
		return llm.Answer{Text: a, StopReason: llm.EndTurn, Model: "a-model", InputTokens: 10, OutputTokens: 5}, nil
	case llm.Answer:
		return a, nil
	case error:
		return llm.Answer{}, a
	}
	s.t.Fatal("the script holds something else")
	return llm.Answer{}, nil
}

type modelFunc func(context.Context, llm.Request) (llm.Answer, error)

func (f modelFunc) Ask(ctx context.Context, r llm.Request) (llm.Answer, error) { return f(ctx, r) }

func understand(t *testing.T, brief string, answers ...any) (Result, []Call, *script, error) {
	t.Helper()
	s := &script{t: t, answers: answers}
	var calls []Call
	result, err := Understand(context.Background(), s, Config{Model: "asked-for", Effort: "medium", MaxTokens: 100}, brief, func(c Call) { calls = append(calls, c) })
	if len(s.asked) != len(answers) {
		t.Errorf("the model was asked %d times, want %d", len(s.asked), len(answers))
	}
	if len(calls) != len(s.asked) || len(calls) > MaxCalls {
		t.Errorf("%d calls were written down for %d", len(calls), len(s.asked))
	}
	for i, c := range calls {
		if c.Attempt != i+1 {
			t.Errorf("call %d is written down as attempt %d", i+1, c.Attempt)
		}
	}
	return result, calls, s, err
}

func text(t *testing.T, a answer) string {
	t.Helper()
	encoded, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

const konyaBrief = "Konya'daki silver üyelere ve sadık müşterilere duyuralım."

// good is an answer to konyaBrief that is in order: two mapped phrases and
// an honest "unclear".
func good(t *testing.T) answer {
	return written(t, "filtered", all(konya, silver), p("Konya'daki", "c1"), p("silver üyelere", "c2"),
		Phrase{Text: "sadık müşterilere", Verdict: Unclear, Note: "hangi seviye?"})
}
