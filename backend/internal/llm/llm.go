// Package llm asks Claude one question and returns its answer. It knows how
// a call is made and how it can end, and nothing about campaigns.
//
// The rest of the code uses the interface Model. Its one real implementation
// is Claude, below; a test puts a function in its place.
package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// The ways an answer can end that the callers tell apart. Every other stop
// reason is passed on as Claude gave it.
const (
	// EndTurn: the answer is complete. It is the only one whose text may be used.
	EndTurn = "end_turn"
	// Refusal: Claude declined. The request is not sent again.
	Refusal = "refusal"
	// MaxTokens: the answer was cut off at the limit.
	MaxTokens = "max_tokens"
	// SchemaFailed: the answer never matched the schema, and is not one.
	SchemaFailed = "schema_enforcement_failed"
)

// Request is one question. There are no tools and there is no conversation:
// what is fixed goes into System, what this call is about into User.
type Request struct {
	Model  string
	Effort string
	// System is the same for every call of one kind, so that it can be cached.
	System string
	User   string
	// Schema is the JSON schema the answer has to follow.
	Schema map[string]any
	// MaxTokens limits the whole answer, with the thinking before it.
	MaxTokens int64
	// OnText, when set, gets the text of the answer piece by piece while it
	// is written. What it got is worth nothing until the answer has ended
	// with EndTurn.
	OnText func(piece string)
}

// Answer is what came back. An answer that did not end with EndTurn is an
// Answer too, and no error: it was made and paid for, and what follows from
// it depends on the caller.
type Answer struct {
	// Text is the last text block of the answer. The blocks before it are
	// Claude's thinking.
	Text string
	// Model is the model that answered, as the answer names it.
	Model      string
	StopReason string
	// Refused says, for a refusal, which kind of rule it was about. It may
	// be empty.
	Refused string

	InputTokens, OutputTokens int64
	// CacheRead is how many of the input tokens came from the cache.
	CacheRead int64
	Took      time.Duration
}

// Model answers a request.
type Model interface {
	Ask(ctx context.Context, r Request) (Answer, error)
}

// ErrNoEnd is an answer that stopped arriving before it said how it ended.
var ErrNoEnd = errors.New("the answer stopped before its end")

// Claude is the Claude API.
type Claude struct {
	client anthropic.Client
}

// New returns a client with this key. An empty baseURL is the real API.
//
// The key and the address are taken from the arguments and from nowhere
// else. By default the SDK also looks for a key, a token, a profile and an
// address in the environment and in the home folder: a client that was meant
// for the mock would then find a real key, and spend money with it.
func New(apiKey, baseURL string) (*Claude, error) {
	if apiKey == "" {
		return nil, errors.New("no key for the Claude API")
	}
	options := []option.RequestOption{
		option.WithoutEnvironmentDefaults(),
		option.WithAPIKey(apiKey),
		// A call that Claude may have answered is never repeated here. The
		// caller has a limit for its calls and writes each one down, and a
		// repeat that it does not see would break both.
		option.WithMaxRetries(0),
		option.WithHTTPClient(&http.Client{}),
	}
	if baseURL != "" {
		options = append(options, option.WithBaseURL(baseURL))
	}
	return &Claude{client: anthropic.NewClient(options...)}, nil
}

// Ask sends one request and reads the answer to its end. The answer is
// always streamed, also when nobody watches it: a long answer that arrives
// in one piece can run into the time limit of something on the way.
func (c *Claude) Ask(ctx context.Context, r Request) (Answer, error) {
	started := time.Now()
	stream := c.client.Messages.NewStreaming(ctx, parameters(r))
	defer func() { _ = stream.Close() }()

	var message anthropic.Message
	ended := false
	for stream.Next() {
		event := stream.Current()
		if err := message.Accumulate(event); err != nil {
			return Answer{Took: time.Since(started)}, fmt.Errorf("read the answer of Claude: %w", err)
		}
		switch e := event.AsAny().(type) {
		case anthropic.ContentBlockDeltaEvent:
			if piece, ok := e.Delta.AsAny().(anthropic.TextDelta); ok && r.OnText != nil {
				r.OnText(piece.Text)
			}
		case anthropic.MessageStopEvent:
			ended = true
		}
	}
	answer := counted(message, time.Since(started))
	if err := stream.Err(); err != nil {
		return answer, explain(err)
	}
	// A connection that is closed in the middle can look like the end of the
	// stream. Only the last event, after a reason to stop, is the end.
	if !ended || answer.StopReason == "" {
		return answer, ErrNoEnd
	}
	for _, block := range message.Content {
		if text, ok := block.AsAny().(anthropic.TextBlock); ok {
			answer.Text = text.Text
		}
	}
	if answer.StopReason == Refusal {
		answer.Refused = string(message.StopDetails.Category)
	}
	return answer, nil
}

func parameters(r Request) anthropic.MessageNewParams {
	return anthropic.MessageNewParams{
		Model:     anthropic.Model(r.Model),
		MaxTokens: r.MaxTokens,
		System: []anthropic.TextBlockParam{{
			Text:         r.System,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}},
		Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(r.User))},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffort(r.Effort),
			Format: anthropic.JSONOutputFormatParam{Schema: r.Schema},
		},
	}
}

// counted is an answer without its text: what is known of a call however it
// ended.
func counted(message anthropic.Message, took time.Duration) Answer {
	return Answer{
		Model:        string(message.Model),
		StopReason:   string(message.StopReason),
		InputTokens:  message.Usage.InputTokens + message.Usage.CacheReadInputTokens + message.Usage.CacheCreationInputTokens,
		OutputTokens: message.Usage.OutputTokens,
		CacheRead:    message.Usage.CacheReadInputTokens,
		Took:         took,
	}
}

// StatusError is a request that the API refused.
type StatusError struct {
	Status int
	// RetryAfter is how long the API asks to wait, and 0 when it does not say.
	RetryAfter time.Duration
	err        error
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("the Claude API answered %d: %v", e.Status, e.err)
}

func (e *StatusError) Unwrap() error { return e.err }

func explain(err error) error {
	var refused *anthropic.Error
	if !errors.As(err, &refused) {
		return fmt.Errorf("ask Claude: %w", err)
	}
	if refused.StatusCode < http.StatusBadRequest {
		// The request was taken, and the error came in the middle of the
		// answer. Its status is that of the stream, 200, and says nothing.
		return fmt.Errorf("the answer of Claude broke off: %w", err)
	}
	status := &StatusError{Status: refused.StatusCode, err: err}
	if refused.Response != nil {
		if seconds, err := strconv.Atoi(refused.Response.Header.Get("Retry-After")); err == nil && seconds > 0 {
			status.RetryAfter = time.Duration(seconds) * time.Second
		}
	}
	return status
}
