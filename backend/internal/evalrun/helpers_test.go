package evalrun

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/eval"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/mockclaude"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

func briefs(t *testing.T) map[string]eval.Brief {
	t.Helper()
	all, err := eval.Briefs()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]eval.Brief{}
	for _, b := range all {
		byName[b.Name] = b
	}
	return byName
}

// selects answers with the same customers for every rule.
func selects(ids ...int64) People {
	return func(context.Context, segment.Segment) ([]int64, error) { return ids, nil }
}

func phrase(text, verdict string, ids ...string) audience.Phrase {
	return audience.Phrase{Text: text, Role: audience.RoleAudience, Verdict: verdict, ConditionIDs: ids}
}

func reading(s segment.Segment, phrases ...audience.Phrase) audience.Result {
	return audience.Result{Reading: audience.Reading{Phrases: phrases, Segment: s, Channels: []string{"email", "sms"}, Warnings: []audience.Warning{{Kind: audience.UnusedText}}}}
}

// model is the mock behind the real client, with calls that can be made to
// fail.
type model struct {
	llm.Model
	mu    sync.Mutex
	calls int
	fail  func(call int, q llm.Request) error
	used  int64 // the tokens each answer says it took
}

func (m *model) Ask(ctx context.Context, q llm.Request) (llm.Answer, error) {
	m.mu.Lock()
	m.calls++
	call := m.calls
	m.mu.Unlock()
	if m.fail != nil {
		if err := m.fail(call, q); err != nil {
			return llm.Answer{}, err
		}
	}
	a, err := m.Model.Ask(ctx, q)
	if m.used > 0 {
		a.OutputTokens = m.used
	}
	return a, err
}

func mock(t *testing.T) *model {
	t.Helper()
	server := httptest.NewServer(mockclaude.Handler(mockclaude.Marketing))
	t.Cleanup(server.Close)
	claude, err := llm.New("the-mock-needs-no-key", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &model{Model: claude}
}

type kept struct {
	mu  sync.Mutex
	raw []Raw
}

func (k *kept) keep(r Raw) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.raw = append(k.raw, r)
	return nil
}

func config(k *kept) Config {
	return Config{Reader: audience.DefaultConfig(), Writer: writer.DefaultConfig(), Runs: 3, MaxUSD: 1, Parallel: 2, Pause: time.Millisecond, Limit: 20 * time.Second, Keep: k.keep}
}
