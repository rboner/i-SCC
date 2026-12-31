package llm

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Call is one call to the model, for the table llm_calls. It holds nothing
// of what was asked.
type Call struct {
	Attempt    int
	Model      string
	StopReason string
	// Codes name what was wrong with the answer.
	Codes                     []string
	InputTokens, OutputTokens int64
	Took                      time.Duration
}

// Session makes the calls for one piece of work: a question, and perhaps a
// correction of its answer. Over all of them it repeats one call, whichever
// it is that did not bring a whole answer.
type Session struct {
	Model Model
	// Record gets every call, also one that failed.
	Record func(Call)
	// Again, when set, is told before a call is repeated, with the code of what
	// was wrong with the last one: what was streamed so far is worth nothing.
	Again func(code string)

	attempts int
	repeated bool
	room     int64 // the limit of the next answer, once one was cut off
}

// Two of the codes: an answer that was longer than its limit, and none at all.
const (
	CutOff   = "cut_off"
	NoAnswer = "no_answer"
)

// Ended is how a question ended that has no answer to read. The zero value
// says that there was one.
type Ended struct {
	// Refused: Claude declined. Kind says which kind of rule it was about,
	// and may be empty.
	Refused bool
	Kind    string
	// Problem says why there is no answer, also not the second time, and Code
	// is its word in the table llm_calls.
	Problem string
	Code    string
}

// Ask asks and hands a whole answer to read, which returns the codes of what
// is wrong with it, or an error when it cannot be read at all. Such an
// answer is asked for once more, like one that did not arrive whole.
//
// An error means that the API could not be asked. Everything the model can
// do is an Ended.
func (s *Session) Ask(ctx context.Context, r Request, read func(text string) (codes []string, err error)) (Ended, error) {
	for {
		s.attempts++
		if s.room > 0 {
			r.MaxTokens = s.room
		}
		got, err := s.Model.Ask(ctx, r)
		call := Call{Attempt: s.attempts, Model: got.Model, StopReason: got.StopReason, InputTokens: got.InputTokens, OutputTokens: got.OutputTokens, Took: got.Took}
		if call.Model == "" {
			call.Model = r.Model
		}
		done := func(codes ...string) {
			call.Codes = codes
			s.Record(call)
		}

		var problem, code string
		switch {
		case err != nil:
			code = NoAnswer
			done(code)
			if s.repeated || !worthRepeating(ctx, err) {
				return Ended{}, err
			}
			if err := wait(ctx, err); err != nil {
				return Ended{}, err
			}
		case got.StopReason == Refusal:
			done("refused")
			return Ended{Refused: true, Kind: got.Refused}, nil
		case got.StopReason == MaxTokens:
			code, problem = CutOff, "the answer was cut off at its limit"
			done(code)
			s.room = 2 * r.MaxTokens
		case got.StopReason == SchemaFailed:
			code, problem = "schema_failed", "the answer did not get into the form that was asked for"
			done(code)
		case got.StopReason != EndTurn:
			done("unexpected_stop")
			return Ended{Problem: fmt.Sprintf("the answer ended with %q", got.StopReason), Code: "unexpected_stop"}, nil
		default:
			codes, err := read(got.Text)
			if err == nil {
				done(codes...)
				return Ended{}, nil
			}
			code, problem = "not_json", err.Error()
			done(code)
		}
		if s.repeated {
			return Ended{Problem: problem, Code: code}, nil
		}
		s.repeated = true
		if s.Again != nil {
			s.Again(code)
		}
	}
}

// MaxWait is the longest that one repeat waits for an API that asks for time.
// Somebody is looking at the screen meanwhile.
const MaxWait = 20 * time.Second

// wait waits as long as the API asked for, and not at all when it did not.
// An API that asks for more than MaxWait is given up.
func wait(ctx context.Context, err error) error {
	var status *StatusError
	if !errors.As(err, &status) || status.RetryAfter == 0 {
		return nil
	}
	if status.RetryAfter > MaxWait {
		return err
	}
	select {
	case <-time.After(status.RetryAfter):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// worthRepeating says whether the same call could go better a second time.
// A request that the API refused as wrong stays wrong, and nobody waits any
// more when the context is over.
func worthRepeating(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var status *StatusError
	if errors.As(err, &status) {
		return status.Status == 408 || status.Status == 429 || status.Status >= 500
	}
	return true
}
