package audience

import (
	"context"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/mockclaude"
)

// A call that failed has no model in its answer. The one that was asked is
// written down for it, and how long it took.
func TestWhatIsWrittenDownOfACall(t *testing.T) {
	var asked int
	twice := written(t, "filtered", all(konya), p("Konyalı", "c1"), p("silver uyelere", "c1"))
	server := httptest.NewServer(mockclaude.Handler(func(mockclaude.Request) mockclaude.Reply {
		if asked++; asked == 1 {
			return mockclaude.Reply{Status: 529}
		}
		return mockclaude.Reply{Text: text(t, twice)}
	}))
	defer server.Close()
	claude, err := llm.New("test-key", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var calls []Call
	if _, err := Understand(context.Background(), claude, DefaultConfig(), "Konya'daki silver üyelere", func(c Call) { calls = append(calls, c) }); err != nil || len(calls) != 3 {
		t.Fatalf("%d calls, %v", len(calls), err)
	}
	if failed := calls[0]; failed.Model != DefaultConfig().Model || failed.Took <= 0 || !slices.Equal(failed.Codes, []string{"no_answer"}) {
		t.Errorf("the call that failed: %+v", failed)
	}
	if !slices.Equal(calls[1].Codes, []string{"phrase_not_in_brief"}) {
		t.Errorf("two phrases with the same mistake: %q, want the code once", calls[1].Codes)
	}
}
