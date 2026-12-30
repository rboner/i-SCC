package llm_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/mockclaude"
)

var schema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []any{"body"},
	"properties": map[string]any{"body": map[string]any{"type": "string"}},
}

func question() llm.Request {
	return llm.Request{Model: "claude-opus-5-6", Effort: "medium", System: "fixed", User: "the question", Schema: schema, MaxTokens: 1000}
}

// ask puts the real client before the mock and asks once.
func ask(t *testing.T, r llm.Request, reply func(mockclaude.Request) mockclaude.Reply) (llm.Answer, int, error) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(mockclaude.Handler(func(r mockclaude.Request) mockclaude.Reply {
		calls.Add(1)
		return reply(r)
	}))
	t.Cleanup(server.Close)
	claude, err := llm.New("test-key", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	answer, err := claude.Ask(ctx, r)
	return answer, int(calls.Load()), err
}

func says(reply mockclaude.Reply) func(mockclaude.Request) mockclaude.Reply {
	return func(mockclaude.Request) mockclaude.Reply { return reply }
}

const long = `{"body": "Merhaba, \"kış\" indirimi bugün başladı ve ay sonuna kadar sürüyor."}`

// The text of an answer is its last block, and not the thinking before it,
// and it arrives piece by piece while it is written.
func TestAnAnswerIsReadPieceByPiece(t *testing.T) {
	var got mockclaude.Request
	var pieces []string
	r := question()
	r.OnText = func(piece string) { pieces = append(pieces, piece) }
	answer, _, err := ask(t, r, func(r mockclaude.Request) mockclaude.Reply {
		got = r
		return mockclaude.Reply{Text: long}
	})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Text != long || answer.StopReason != llm.EndTurn || answer.Model != "claude-opus-5-6" {
		t.Errorf("the answer: %+v", answer)
	}
	if len(pieces) < 3 || strings.Join(pieces, "") != long {
		t.Errorf("the pieces %q do not make the answer", pieces)
	}
	if answer.InputTokens <= 0 || answer.OutputTokens <= 0 || answer.CacheRead <= 0 || answer.CacheRead >= answer.InputTokens || answer.Took <= 0 {
		t.Errorf("what the call cost was not read: %+v", answer)
	}
	if got.Model != r.Model || got.Effort != "medium" || got.System != "fixed" || got.User != "the question" || got.MaxTokens != 1000 {
		t.Errorf("the API was asked %+v", got)
	}
}

// Each way an answer can end is passed on with its name. None of them is an
// error: the answer was made.
func TestHowAnAnswerEndedIsPassedOn(t *testing.T) {
	for _, reason := range []string{llm.MaxTokens, llm.SchemaFailed, "model_context_window_exceeded"} {
		answer, calls, err := ask(t, question(), says(mockclaude.Reply{Text: `{"body": "Merh`, StopReason: reason}))
		if err != nil || answer.StopReason != reason || calls != 1 {
			t.Errorf("%s: %+v, %v after %d calls", reason, answer, err, calls)
		}
	}
	answer, _, err := ask(t, question(), says(mockclaude.Reply{StopReason: llm.Refusal, Refused: "cyber"}))
	if err != nil || answer.StopReason != llm.Refusal || answer.Refused != "cyber" || answer.Text != "" {
		t.Errorf("a refusal: %+v, %v", answer, err)
	}
}

// An answer that stops in the middle is no answer, also when the connection
// is closed without a word and looks like the end of the stream.
func TestAnAnswerThatStopsInTheMiddleIsAnError(t *testing.T) {
	if answer, _, err := ask(t, question(), says(mockclaude.Reply{Text: long, CutAfter: 2})); !errors.Is(err, llm.ErrNoEnd) || answer.Text != "" {
		t.Errorf("a connection that was closed: %+v, %v", answer, err)
	}
	if answer, _, err := ask(t, question(), says(mockclaude.Reply{Text: long, BreakAfter: 2})); err == nil || answer.Text != "" {
		t.Errorf("a connection that broke: %+v, %v", answer, err)
	}
	if answer, _, err := ask(t, question(), says(mockclaude.Reply{Text: long, FailAfter: 2})); err == nil || answer.Text != "" {
		t.Errorf("an error in the middle of the stream: %+v, %v", answer, err)
	}
}

// The client asks once. Its caller counts the calls and has a limit for
// them; a repeat of the SDK would be in neither.
func TestACallIsNotRepeated(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, 529} {
		_, calls, err := ask(t, question(), says(mockclaude.Reply{Status: status}))
		var refused *llm.StatusError
		if !errors.As(err, &refused) || refused.Status != status || calls != 1 {
			t.Errorf("status %d: %v after %d calls, want the status after one", status, err, calls)
		}
	}
}

// The key and the address are the ones the client was given. A real key in
// the environment is not looked at, and neither is another address.
func TestTheEnvironmentIsNotLookedAt(t *testing.T) {
	var key string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("authorization") + r.Header.Get("x-api-key")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	t.Setenv("ANTHROPIC_API_KEY", "a-key-of-the-environment")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "a-token-of-the-environment")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	claude, err := llm.New("the-key-it-was-given", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := claude.Ask(context.Background(), question()); err == nil {
		t.Error("a 401 is an answer")
	}
	if !strings.Contains(key, "the-key-it-was-given") || strings.Contains(key, "environment") {
		t.Errorf("the API was called with %q", key)
	}
	if _, err := llm.New("", server.URL); err == nil {
		t.Error("a client without a key was made")
	}
}

// A caller that goes away ends the call.
func TestACallEndsWithItsContext(t *testing.T) {
	server := httptest.NewServer(mockclaude.Handler(says(mockclaude.Reply{Text: long, Pause: 2 * time.Second})))
	defer server.Close()
	claude, err := llm.New("test-key", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := claude.Ask(ctx, question()); !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > time.Second {
		t.Errorf("after %v: %v", time.Since(started), err)
	}
}
