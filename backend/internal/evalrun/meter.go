package evalrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rboner/i-SCC/backend/internal/llm"
)

// prices are what a million tokens cost, in and out, by the price list of
// Anthropic of 2026-12-10. What is read from the cache costs a twentieth. A
// model that is not here counts as a dear one: a limit that guesses too low
// is none.
var prices = map[string][2]float64{
	"claude-opus-5-6":   {4, 20},
	"claude-sonnet-5-6": {2, 10},
}

// cost is what a call cost, or a little more: what is not read from the
// cache is counted as if it had been written to it, which costs a quarter more.
func cost(model string, a llm.Answer) float64 {
	price, ok := prices[model]
	if !ok {
		price = [2]float64{10, 50}
	}
	return (1.25*price[0]*float64(a.InputTokens-a.CacheRead) + price[0]/20*float64(a.CacheRead) + price[1]*float64(a.OutputTokens)) / 1e6
}

// costAtMost is what a call cost whose answer did not come whole. How long
// the answer was before it broke off is not told, so it counts as long as it
// may be, and what was asked as one token for each byte, which is more than
// it has. A request that was refused at once costs nothing.
func costAtMost(q llm.Request, a llm.Answer, err error) float64 {
	var refused *llm.StatusError
	if errors.As(err, &refused) && a.InputTokens == 0 {
		return 0
	}
	schema, _ := json.Marshal(q.Schema)
	a.InputTokens = max(a.InputTokens, int64(len(q.System)+len(q.User)+len(schema)))
	a.OutputTokens = max(a.OutputTokens, q.MaxTokens)
	return cost(q.Model, a)
}

// meter is the model for one step of one brief. It keeps every answer, adds
// up what it cost, and asks no more when the limit is reached.
type meter struct {
	*run
	at    Raw
	calls int
}

func (m *meter) Ask(ctx context.Context, q llm.Request) (llm.Answer, error) {
	if err := m.mayAsk(ctx); err != nil {
		return llm.Answer{}, err
	}
	a, err := m.model.Ask(ctx, q)
	raw := m.at
	raw.Model, raw.StopReason, raw.Text = a.Model, a.StopReason, a.Text
	raw.InputTokens, raw.CachedTokens, raw.OutputTokens, raw.Milliseconds = a.InputTokens, a.CacheRead, a.OutputTokens, a.Took.Milliseconds()
	if err != nil {
		raw.Error = err.Error()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	m.report.Calls++
	m.report.InputTokens += a.InputTokens
	m.report.CachedTokens += a.CacheRead
	m.report.OutputTokens += a.OutputTokens
	if m.cfg.Real && err == nil {
		m.report.USD += cost(q.Model, a)
	} else if m.cfg.Real {
		m.report.USD += costAtMost(q, a, err)
	}
	if kept := m.cfg.Keep(raw); kept != nil {
		// The next answer would be lost too, and paid for as well.
		lost := &brokenError{fmt.Errorf("keep an answer: %w", kept)}
		if m.why == nil {
			m.why = lost
		}
		return a, lost
	}
	return a, err
}
