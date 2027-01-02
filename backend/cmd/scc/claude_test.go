package main

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/api"
	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// The page shows who reads the briefs, and whether a key is there. The API that
// is started says it from its own settings. No brief is read, so no request goes
// to the real Claude.
func TestTheAPISaysWhoReads(t *testing.T) {
	s := newStage(t)
	for _, c := range []struct {
		mode, key string
		want      map[string]any
	}{
		{"mock", "", map[string]any{"llm_mode": "mock", "key_set": false}},
		{"mock", "a-key", map[string]any{"llm_mode": "mock", "key_set": true}},
		{"real", "a-key", map[string]any{"llm_mode": "real", "key_set": true}},
	} {
		s.env["LLM_MODE"], s.env["ANTHROPIC_API_KEY"] = c.mode, c.key
		api, _, stop := s.serve()
		if status, got := ask(t, "GET", api+"/api/mode", ""); status != http.StatusOK || !maps.Equal(got, c.want) {
			t.Errorf("LLM_MODE %q and the key %q: status %d, %v; want %v", c.mode, c.key, status, got, c.want)
		}
		stop()
	}
}

// The stand-in for Claude runs as a command of its own and answers the real
// client.
func TestTheMockOfClaudeServes(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	out := &lines{}
	served := make(chan error, 1)
	go func() {
		served <- run(ctx, []string{"llm-mock"}, env(map[string]string{"LLM_MOCK_ADDR": "127.0.0.1:0"}), out)
	}()
	var address string
	for deadline := time.Now().Add(10 * time.Second); address == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if line, _, found := strings.Cut(out.String(), "\n"); found {
			address = strings.TrimPrefix(line, "llm-mock: listening on ")
		}
	}
	by, err := models(env(map[string]string{"LLM_MOCK_URL": "http://" + address}), nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := audience.Understand(ctx, by.Reader.Model, by.Reader.Config, "Bursa'daki gold üyelerimize yazalım.", func(audience.Call) {})
	if err != nil || result.Outcome != audience.Ready {
		t.Errorf("a brief read by the mock at %q: %+v, %v", address, result, err)
	}
	// The page shows a text while it comes, so here it takes its time.
	began, pieces := time.Now(), 0
	order := writer.Order{Channel: broker.SMS, Offer: audience.Offer{Discount: "%20 indirim", Code: "BURSA20"}}
	text, err := writer.Write(ctx, by.Author.Model, by.Author.Config, order, nil, func(writer.Event) { pieces++ }, func(llm.Call) {})
	if took := time.Since(began); err != nil || text.Outcome != writer.Ready || pieces < 4 || took < 500*time.Millisecond {
		t.Errorf("a text of the mock: %+v, %v, in %d pieces and %v, want half a second at least", text, err, pieces, took)
	}
	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the mock ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the mock did not stop when its context ended")
	}
}

// Who answers is said by LLM_MODE and by nothing else. A key alone does
// not spend money, a real mode without a key does not become the mock, and
// the real key never goes to the mock. No request is made here.
func TestWhoAnswers(t *testing.T) {
	const mock = "http://127.0.0.1:1"
	for what, c := range map[string]struct {
		env              map[string]string
		key, address, as string
		says             string
	}{
		"nothing said":             {map[string]string{"LLM_MOCK_URL": mock}, "the-mock-needs-no-key", mock, "mock", ""},
		"mock":                     {map[string]string{"LLM_MODE": "mock", "LLM_MOCK_URL": mock}, "the-mock-needs-no-key", mock, "mock", ""},
		"mock, and there is a key": {map[string]string{"LLM_MODE": "mock", "LLM_MOCK_URL": mock, "ANTHROPIC_API_KEY": "a-key"}, "the-mock-needs-no-key", mock, "mock", ""},
		"only a key":               {map[string]string{"LLM_MOCK_URL": mock, "ANTHROPIC_API_KEY": "a-key"}, "the-mock-needs-no-key", mock, "mock", ""},
		"real":                     {map[string]string{"LLM_MODE": "real", "LLM_MOCK_URL": mock, "ANTHROPIC_API_KEY": "a-key"}, "a-key", "", "", ""},
		"real without a key":       {map[string]string{"LLM_MODE": "real", "LLM_MOCK_URL": mock}, "", "", "", "ANTHROPIC_API_KEY is not set"},
		"mock without an address":  {map[string]string{}, "", "", "", "LLM_MOCK_URL is not set"},
		"a mode that nobody knows": {map[string]string{"LLM_MODE": "Real", "ANTHROPIC_API_KEY": "a-key"}, "", "", "", "want mock or real"},
	} {
		key, address, as, err := llmSettings(env(c.env))
		if key != c.key || address != c.address || as != c.as || (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: key %q, address %q, name %q, %v", what, key, address, as, err)
		}
	}
	by, err := models(env(map[string]string{"LLM_MOCK_URL": mock}), nil)
	if err != nil || by.Reader.As != "mock" || by.Author.As != "mock" || !by.Reader.Free || by.Mode != (api.Mode{LLM: "mock"}) || by.Reader.Model == nil || by.Author.Model == nil {
		t.Errorf("the mock: %+v, %v", by, err)
	}
	by, err = models(env(map[string]string{"LLM_MODE": "real", "ANTHROPIC_API_KEY": "a-key"}), nil)
	if err != nil || by.Reader.As != "claude-opus-5-6" || by.Reader.Free || by.Reader.Config.Effort != "medium" || by.Author.As != "claude-sonnet-5-6" || by.Author.Config.Effort != "medium" || by.Mode != (api.Mode{LLM: "real", KeySet: true}) {
		t.Errorf("Claude: %+v, %v", by, err)
	}
	by, err = models(env(map[string]string{"LLM_MODE": "real", "ANTHROPIC_API_KEY": "a-key", "CLAUDE_AUDIENCE_MODEL": "another-model", "CLAUDE_AUDIENCE_EFFORT": "high", "CLAUDE_TEXT_MODEL": "a-third", "CLAUDE_TEXT_EFFORT": "low"}), nil)
	if err != nil || by.Reader.As != "another-model" || by.Reader.Config.Model != "another-model" || by.Reader.Config.Effort != "high" || by.Author.As != "a-third" || by.Author.Config.Model != "a-third" || by.Author.Config.Effort != "low" {
		t.Errorf("other models: %+v, %v", by, err)
	}
}
