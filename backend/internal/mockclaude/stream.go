package mockclaude

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
	"unicode/utf8"
)

// stream sends an answer as the real API does: a block of thinking whose
// text is left out, then the text in pieces, then how it ended.
func stream(ctx context.Context, w http.ResponseWriter, request Request, answer Reply) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	e := events{w: w, flush: http.NewResponseController(w)}
	e.start(request)
	if answer.Text != "" && !e.text(ctx, answer) {
		return
	}
	e.end(answer)
}

// events writes the events of one answer.
type events struct {
	w     http.ResponseWriter
	flush *http.ResponseController
}

func (e events) send(event string, data map[string]any) {
	data["type"] = event
	encoded, err := json.Marshal(data)
	if err != nil {
		panic(err) // maps of strings and numbers always encode
	}
	_, _ = fmt.Fprintf(e.w, "event: %s\ndata: %s\n\n", event, encoded)
	_ = e.flush.Flush()
}

// tokens counts about four letters as one token. The numbers are made up, and
// only there so that something is counted.
func tokens(s string) int { return utf8.RuneCountInString(s)/4 + 1 }

// start sends what comes before the text: the message, and a block of thinking.
func (e events) start(request Request) {
	// Without the mark nothing comes from a cache, and the fixed part is
	// paid for like the rest.
	fresh, kept := tokens(request.User)+tokens(request.System), 0
	if request.Cached {
		fresh, kept = tokens(request.User), tokens(request.System)
	}
	e.send("message_start", map[string]any{"message": map[string]any{
		"id": "msg_mock", "type": "message", "role": "assistant", "model": request.Model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "stop_details": nil,
		"usage": map[string]any{"input_tokens": fresh, "cache_creation_input_tokens": 0, "cache_read_input_tokens": kept, "output_tokens": 1},
	}})
	e.send("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}})
	e.send("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "thinking_delta", "thinking": ""}})
	e.send("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "signature_delta", "signature": "bW9jaw=="}})
	e.send("content_block_stop", map[string]any{"index": 0})
	e.send("ping", map[string]any{})
}

// text sends the text in pieces and says whether the answer goes on after it:
// a test can ask for one that fails, is cut or breaks off in the middle.
func (e events) text(ctx context.Context, answer Reply) (goesOn bool) {
	e.send("content_block_start", map[string]any{"index": 1, "content_block": map[string]any{"type": "text", "text": ""}})
	for i, piece := range pieces(answer.Text) {
		if answer.FailAfter > 0 && i == answer.FailAfter {
			e.send("error", map[string]any{"error": map[string]string{"type": "overloaded_error", "message": "Overloaded"}})
			return false
		}
		if answer.CutAfter > 0 && i == answer.CutAfter {
			return false
		}
		if answer.BreakAfter > 0 && i == answer.BreakAfter {
			panic(http.ErrAbortHandler) // the way to end a connection without its end
		}
		if answer.Pause > 0 {
			select {
			case <-time.After(answer.Pause):
			case <-ctx.Done():
				return false // nobody reads any more
			}
		}
		e.send("content_block_delta", map[string]any{"index": 1, "delta": map[string]any{"type": "text_delta", "text": piece}})
	}
	e.send("content_block_stop", map[string]any{"index": 1})
	return true
}

// end sends why the answer stopped.
func (e events) end(answer Reply) {
	var details any
	if answer.StopReason == "refusal" {
		var category any
		if answer.Refused != "" {
			category = answer.Refused
		}
		details = map[string]any{"type": "refusal", "category": category, "explanation": nil}
	}
	e.send("message_delta", map[string]any{
		"delta": map[string]any{"stop_reason": answer.StopReason, "stop_sequence": nil, "stop_details": details, "container": nil},
		"usage": map[string]any{"output_tokens": tokens(answer.Text) + 20},
	})
	e.send("message_stop", map[string]any{})
}

// pieces cuts a text into the parts it is sent in: a few letters each, never
// through the middle of one, and with no regard for where a value, a word or
// an escape of the JSON ends.
func pieces(s string) []string {
	const size = 12
	letters := []rune(s)
	var out []string
	for len(letters) > size {
		out = append(out, string(letters[:size]))
		letters = letters[size:]
	}
	return append(out, string(letters))
}
