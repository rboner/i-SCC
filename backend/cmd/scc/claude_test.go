package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/audience"
)

// Who reads a brief is said by LLM_MODE and by nothing else. A key alone does
// not spend money, a real mode without a key does not become the mock, and
// the real key never goes to the mock. No request is made here.
func TestWhoReadsABrief(t *testing.T) {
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
	ask, err := asker(env(map[string]string{"LLM_MOCK_URL": mock}), nil)
	if err != nil || ask.As != "mock" || ask.Mode() != "mock" || ask.Model == nil || ask.Config.Model != "claude-opus-5-6" {
		t.Errorf("the mock: %+v, %v", ask, err)
	}
	ask, err = asker(env(map[string]string{"LLM_MODE": "real", "ANTHROPIC_API_KEY": "a-key", "CLAUDE_AUDIENCE_MODEL": "another-model", "CLAUDE_AUDIENCE_EFFORT": "high"}), nil)
	if err != nil || ask.As != "another-model" || ask.Mode() != "real" || ask.Config.Model != "another-model" || ask.Config.Effort != "high" {
		t.Errorf("another model: %+v, %v", ask, err)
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
	ask, err := asker(env(map[string]string{"LLM_MOCK_URL": "http://" + address}), nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := audience.Understand(ctx, ask.Model, ask.Config, "Bursa'daki gold üyelerimize yazalım.", func(audience.Call) {})
	if err != nil || result.Outcome != audience.Ready {
		t.Errorf("a brief read by the mock at %q: %+v, %v", address, result, err)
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
