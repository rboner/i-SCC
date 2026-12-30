// Package mockclaude stands in for the Claude API. It speaks its HTTP: the
// real client, the reading of the stream and the handling of every way an
// answer can end run against it, without a key and without cost.
//
// It is no model. What it answers is decided by the function it is given.
package mockclaude

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Request is what a call asked for, as far as an answer can depend on it.
type Request struct {
	Model     string
	Effort    string
	MaxTokens int64
	System    string
	User      string
	Schema    map[string]any
	// SchemaJSON is the schema letter by letter, with its fields in the
	// order in which they were sent.
	SchemaJSON string
	// Cached says that the fixed part was sent with the mark that lets the
	// API keep it.
	Cached bool
}

// Reply is what the mock answers.
type Reply struct {
	// Text is the JSON of the answer.
	Text string
	// StopReason is how it ends; empty is end_turn. For any other reason
	// Text may be anything, also half a JSON, as with the real API.
	StopReason string
	// Refused is the category of a refusal.
	Refused string

	// Status, when set, answers with an error and no stream: 429, 529, ...
	Status int
	// RetryAfter goes with Status: the seconds the API asks to wait.
	RetryAfter int
	// FailAfter, when set, sends that many pieces of the text and then an
	// error event, as an overloaded API does in the middle of an answer.
	FailAfter int
	// CutAfter, when set, sends that many pieces and closes the connection
	// without a word, as if the answer were over.
	CutAfter int
	// BreakAfter, when set, sends that many pieces and breaks the connection
	// in the middle of what it was sending.
	BreakAfter int
	// Pause is the wait between two pieces.
	Pause time.Duration
	// Unchecked sends a text that does not follow the schema with end_turn.
	// The real API does not do that; a test of the reader may want it.
	Unchecked bool
}

// Handler answers POST /v1/messages with what reply returns.
func Handler(reply func(Request) Reply) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	mux.HandleFunc("POST /v1/messages", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "" && r.Header.Get("authorization") == "" {
			refuse(w, http.StatusUnauthorized, "authentication_error", "no key")
			return
		}
		if r.Header.Get("anthropic-version") == "" {
			refuse(w, http.StatusBadRequest, "invalid_request_error", "anthropic-version: header is required")
			return
		}
		request, problem := read(r.Body)
		if problem != "" {
			refuse(w, http.StatusBadRequest, "invalid_request_error", problem)
			return
		}
		answer := reply(request)
		if answer.Status != 0 {
			kind := map[int]string{http.StatusTooManyRequests: "rate_limit_error", 529: "overloaded_error"}[answer.Status]
			if kind == "" {
				kind = "api_error"
			}
			if answer.RetryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(answer.RetryAfter))
			}
			refuse(w, answer.Status, kind, "the mock was told to answer with this status")
			return
		}
		if answer.StopReason == "" {
			answer.StopReason = "end_turn"
		}
		if answer.StopReason == "end_turn" && !answer.Unchecked {
			// The real API promises that a complete answer follows the
			// schema. A mock that broke the promise would test the reader
			// against something that does not happen.
			if err := follows(request.Schema, answer.Text); err != nil {
				refuse(w, http.StatusInternalServerError, "api_error", "the mock's own answer does not follow the schema: "+err.Error())
				return
			}
		}
		stream(r.Context(), w, request, answer)
	})
	return mux
}

func refuse(w http.ResponseWriter, status int, kind, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": message}})
}

// read decodes a request, and refuses what the real API refuses for the
// models this project uses: a field it does not know, a way to turn the
// thinking off or to set a temperature, a last word of the assistant, and a
// schema with a keyword that structured outputs do not take.
func read(body io.Reader) (Request, string) {
	type block struct {
		Type         string          `json:"type"`
		Text         string          `json:"text"`
		CacheControl json.RawMessage `json:"cache_control"`
	}
	var raw struct {
		Model     string  `json:"model"`
		MaxTokens int64   `json:"max_tokens"`
		Stream    bool    `json:"stream"`
		System    []block `json:"system"`
		Messages  []struct {
			Role    string  `json:"role"`
			Content []block `json:"content"`
		} `json:"messages"`
		OutputConfig struct {
			Effort string `json:"effort"`
			Format struct {
				Type   string          `json:"type"`
				Schema json.RawMessage `json:"schema"`
			} `json:"format"`
		} `json:"output_config"`
	}
	decoder := json.NewDecoder(io.LimitReader(body, 32<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&raw); err != nil {
		return Request{}, err.Error()
	}
	switch {
	case raw.Model == "":
		return Request{}, "model: field required"
	case raw.MaxTokens < 1:
		return Request{}, "max_tokens: must be at least 1"
	case !raw.Stream:
		return Request{}, "this mock only streams"
	case len(raw.Messages) != 1 || raw.Messages[0].Role != "user":
		return Request{}, "messages: this mock takes one message of the user"
	case !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, raw.OutputConfig.Effort):
		return Request{}, fmt.Sprintf("output_config.effort: %q is not one of low, medium, high, xhigh, max", raw.OutputConfig.Effort)
	case raw.OutputConfig.Format.Type != "json_schema":
		return Request{}, "output_config.format.type: this mock answers with JSON only"
	}
	var schema map[string]any
	if err := json.Unmarshal(raw.OutputConfig.Format.Schema, &schema); err != nil {
		return Request{}, "output_config.format.schema: " + err.Error()
	}
	if err := takes(schema, "output_config.format.schema"); err != nil {
		return Request{}, err.Error()
	}
	join := func(blocks []block) string {
		var parts []string
		for _, b := range blocks {
			parts = append(parts, b.Text)
		}
		return strings.Join(parts, "\n")
	}
	return Request{
		Model: raw.Model, Effort: raw.OutputConfig.Effort, MaxTokens: raw.MaxTokens,
		System: join(raw.System), User: join(raw.Messages[0].Content),
		Schema: schema, SchemaJSON: string(raw.OutputConfig.Format.Schema),
		Cached: slices.ContainsFunc(raw.System, func(b block) bool { return len(b.CacheControl) > 0 }),
	}, ""
}

// stream sends an answer as the real API does: a block of thinking whose
// text is left out, then the text in pieces, then how it ended.
func stream(ctx context.Context, w http.ResponseWriter, request Request, answer Reply) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flush := http.NewResponseController(w)
	send := func(event string, data map[string]any) {
		data["type"] = event
		encoded, err := json.Marshal(data)
		if err != nil {
			panic(err) // maps of strings and numbers always encode
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, encoded)
		_ = flush.Flush()
	}
	// About four letters are one token. The numbers are made up, and only
	// there so that something is counted.
	tokens := func(s string) int { return utf8.RuneCountInString(s)/4 + 1 }

	// Without the mark nothing comes from a cache, and the fixed part is
	// paid for like the rest.
	fresh, kept := tokens(request.User)+tokens(request.System), 0
	if request.Cached {
		fresh, kept = tokens(request.User), tokens(request.System)
	}
	send("message_start", map[string]any{"message": map[string]any{
		"id": "msg_mock", "type": "message", "role": "assistant", "model": request.Model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "stop_details": nil,
		"usage": map[string]any{"input_tokens": fresh, "cache_creation_input_tokens": 0, "cache_read_input_tokens": kept, "output_tokens": 1},
	}})
	send("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}})
	send("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "thinking_delta", "thinking": ""}})
	send("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "signature_delta", "signature": "bW9jaw=="}})
	send("content_block_stop", map[string]any{"index": 0})
	send("ping", map[string]any{})

	if answer.Text != "" {
		send("content_block_start", map[string]any{"index": 1, "content_block": map[string]any{"type": "text", "text": ""}})
		for i, piece := range pieces(answer.Text) {
			if answer.FailAfter > 0 && i == answer.FailAfter {
				send("error", map[string]any{"error": map[string]string{"type": "overloaded_error", "message": "Overloaded"}})
				return
			}
			if answer.CutAfter > 0 && i == answer.CutAfter {
				return
			}
			if answer.BreakAfter > 0 && i == answer.BreakAfter {
				panic(http.ErrAbortHandler) // the way to end a connection without its end
			}
			if answer.Pause > 0 {
				select {
				case <-time.After(answer.Pause):
				case <-ctx.Done():
					return // nobody reads any more
				}
			}
			send("content_block_delta", map[string]any{"index": 1, "delta": map[string]any{"type": "text_delta", "text": piece}})
		}
		send("content_block_stop", map[string]any{"index": 1})
	}
	var details any
	if answer.StopReason == "refusal" {
		var category any
		if answer.Refused != "" {
			category = answer.Refused
		}
		details = map[string]any{"type": "refusal", "category": category, "explanation": nil}
	}
	send("message_delta", map[string]any{
		"delta": map[string]any{"stop_reason": answer.StopReason, "stop_sequence": nil, "stop_details": details, "container": nil},
		"usage": map[string]any{"output_tokens": tokens(answer.Text) + 20},
	})
	send("message_stop", map[string]any{})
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
