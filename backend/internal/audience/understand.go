package audience

import (
	"context"
	"slices"

	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Config says how the model is asked.
type Config struct {
	Model  string
	Effort string
	// MaxTokens limits one answer. An answer that is cut off there is asked
	// for once more, with twice as much.
	MaxTokens int64
}

// DefaultConfig is the choice to start with. It was not measured against
// another one.
func DefaultConfig() Config {
	return Config{Model: "claude-opus-5-6", Effort: "medium", MaxTokens: 16000}
}

// Outcome is what follows from an answer. The model does not say it: it is
// worked out here from what the model wrote.
type Outcome string

const (
	// Ready: there is a rule, and nothing about the audience is open.
	Ready Outcome = "ready"
	// NeedsDecision: a phrase about the audience could not be mapped, and a
	// person decides what becomes of it.
	NeedsDecision Outcome = "needs_decision"
	// NoAudience: the brief does not say who it is for.
	NoAudience Outcome = "no_audience"
	// Refused: Claude declined to answer. It is not asked again.
	Refused Outcome = "refused"
	// Unusable: the answer had mistakes and the correction was not accepted.
	// The reading is that of the first answer, to look at and not to use:
	// the way on is to write the brief anew.
	Unusable Outcome = "unusable"
	// Failed: there was no whole answer, also not the second time.
	Failed Outcome = "failed"
)

// Result is what came of asking about a brief.
type Result struct {
	Outcome Outcome
	Reading Reading
	// Refused is the kind of rule a refusal was about. It may be empty.
	Refused string
	// Problems say, for Unusable and Failed, what was wrong.
	Problems []string
	// Cause is, for Failed, the code of what was wrong with the last answer.
	Cause string
}

// Call is one call to the model, for the table llm_calls.
type Call = llm.Call

// MaxCalls is the most calls one brief can cost: the first, one more when
// the answer did not arrive whole, and one correction.
const MaxCalls = 3

// Understand asks the model about a brief and checks its answer. record gets
// every call, also one that failed.
//
// An error means that the API could not be asked. Everything the model can
// do is a Result.
func Understand(ctx context.Context, m llm.Model, cfg Config, brief string, record func(Call)) (Result, error) {
	a := &asker{ctx: ctx, cfg: cfg, brief: brief, session: llm.Session{Model: m, Record: record}}

	first, err := a.ask(Question(brief))
	if err != nil {
		return Result{}, err
	}
	if first.ended != "" {
		return Result{Outcome: first.ended, Refused: first.refused, Problems: first.problems, Cause: first.cause}, nil
	}
	if len(first.faults) == 0 {
		return Result{Outcome: outcome(first.reading), Reading: first.reading}, nil
	}

	// One correction, with the exact words of the mistakes. An honest
	// "unsupported" or "unclear" is no mistake and is never sent back.
	second, err := a.ask(repairQuestion(brief, first.raw, first.faults))
	if err != nil {
		return Result{}, err
	}
	reject := func(problems ...string) (Result, error) {
		return Result{Outcome: Unusable, Reading: first.reading, Problems: append(messages(first.faults), problems...)}, nil
	}
	switch {
	case second.ended != "":
		return reject(append([]string{"the correction did not arrive"}, second.problems...)...)
	case len(second.faults) > 0:
		return reject(append([]string{"the correction has mistakes too"}, messages(second.faults)...)...)
	}
	if why := overreach(first.answer, second.answer, first.faults); why != "" {
		return reject("the correction changed more than its mistakes: " + why)
	}
	return Result{Outcome: outcome(second.reading), Reading: second.reading}, nil
}

func outcome(r Reading) Outcome {
	switch {
	case len(Open(r.Phrases, r.Segment)) > 0:
		return NeedsDecision
	case r.Segment.Scope == segment.Filtered && r.Segment.Rule == nil:
		return NoAudience
	}
	return Ready
}

func messages(faults []Fault) []string {
	out := make([]string, len(faults))
	for i, f := range faults {
		out[i] = f.Message
	}
	return out
}

// asker asks about one brief.
type asker struct {
	ctx     context.Context
	cfg     Config
	brief   string
	session llm.Session
}

// reply is an answer that was read and checked, or how it ended instead.
type reply struct {
	raw     string
	answer  answer
	reading Reading
	faults  []Fault

	// ended is set when there is no answer to read.
	ended    Outcome
	refused  string
	problems []string
	cause    string
}

func (a *asker) ask(question string) (reply, error) {
	var r reply
	ended, err := a.session.Ask(a.ctx, llm.Request{
		Model: a.cfg.Model, Effort: a.cfg.Effort, System: System(), User: question, Schema: Schema(), MaxTokens: a.cfg.MaxTokens,
	}, func(text string) ([]string, error) {
		parsed, err := decode(text)
		if err != nil {
			return nil, err
		}
		r = reply{raw: text, answer: parsed}
		// Against the brief as the model was shown it.
		r.reading, r.faults = check(parsed, asData(a.brief))
		codes := []string{}
		for _, f := range r.faults {
			if !slices.Contains(codes, f.Code) {
				codes = append(codes, f.Code)
			}
		}
		return codes, nil
	})
	switch {
	case err != nil:
		return reply{}, err
	case ended.Refused:
		return reply{ended: Refused, refused: ended.Kind}, nil
	case ended.Problem != "":
		return reply{ended: Failed, problems: []string{ended.Problem}, cause: ended.Code}, nil
	}
	return r, nil
}
