package mockclaude

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// block is a piece of a message.
type block struct {
	Type         string          `json:"type"`
	Text         string          `json:"text"`
	CacheControl json.RawMessage `json:"cache_control"`
}

func join(blocks []block) string {
	var parts []string
	for _, b := range blocks {
		parts = append(parts, b.Text)
	}
	return strings.Join(parts, "\n")
}

// wire is a request as it comes over the wire.
type wire struct {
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

// wrong says what the API would refuse in a request, or this mock.
func (b wire) wrong() string {
	switch {
	case b.Model == "":
		return "model: field required"
	case b.MaxTokens < 1:
		return "max_tokens: must be at least 1"
	case !b.Stream:
		return "this mock only streams"
	case len(b.Messages) != 1 || b.Messages[0].Role != "user":
		return "messages: this mock takes one message of the user"
	case !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, b.OutputConfig.Effort):
		return fmt.Sprintf("output_config.effort: %q is not one of low, medium, high, xhigh, max", b.OutputConfig.Effort)
	case b.OutputConfig.Format.Type != "json_schema":
		return "output_config.format.type: this mock answers with JSON only"
	}
	return ""
}

// read decodes a request, and refuses what the real API refuses for the
// models this project uses: a field it does not know, a way to turn the
// thinking off or to set a temperature, a last word of the assistant, and a
// schema with a keyword that structured outputs do not take.
func read(from io.Reader) (Request, string) {
	var b wire
	decoder := json.NewDecoder(io.LimitReader(from, 32<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&b); err != nil {
		return Request{}, err.Error()
	}
	if wrong := b.wrong(); wrong != "" {
		return Request{}, wrong
	}
	var schema map[string]any
	if err := json.Unmarshal(b.OutputConfig.Format.Schema, &schema); err != nil {
		return Request{}, "output_config.format.schema: " + err.Error()
	}
	if err := takes(schema, "output_config.format.schema"); err != nil {
		return Request{}, err.Error()
	}
	return Request{
		Model: b.Model, Effort: b.OutputConfig.Effort, MaxTokens: b.MaxTokens,
		System: join(b.System), User: join(b.Messages[0].Content),
		Schema: schema, SchemaJSON: string(b.OutputConfig.Format.Schema),
		Cached: slices.ContainsFunc(b.System, func(b block) bool { return len(b.CacheControl) > 0 }),
	}, ""
}
