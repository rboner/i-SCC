// Package mockclaude stands in for the Claude API. It speaks its HTTP: the
// real client, the reading of the stream and the handling of every way an
// answer can end run against it, without a key and without cost.
//
// It is no model. What it answers is decided by the function it is given.
package mockclaude

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"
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
