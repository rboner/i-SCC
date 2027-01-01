package evalrun

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/eval"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// A call never counts for less than it costs.
func TestWhatACallCosts(t *testing.T) {
	a := llm.Answer{InputTokens: 1_000_000, CacheRead: 400_000, OutputTokens: 100_000}
	for model, want := range map[string]float64{
		"claude-opus-5-6":   0.6*4*1.25 + 0.4*0.2 + 0.1*20,
		"claude-sonnet-5-6": 0.6*2*1.25 + 0.4*0.1 + 0.1*10,
		"another-model":     0.6*10*1.25 + 0.4*0.5 + 0.1*50,
	} {
		if got := cost(model, a); math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: %f, want %f", model, got, want)
		}
	}
}

// An answer that did not come whole counts as dear as it can have been, and a
// request that was refused at once costs nothing.
func TestWhatABrokenCallCosts(t *testing.T) {
	q := llm.Request{Model: "claude-opus-5-6", System: strings.Repeat("a", 700_000), User: strings.Repeat("b", 300_000), MaxTokens: 100_000}
	want := cost(q.Model, llm.Answer{InputTokens: 1_000_004, OutputTokens: 100_000}) // the schema is "null"
	for what, c := range map[string]struct {
		a    llm.Answer
		err  error
		want float64
	}{
		"refused at once":               {llm.Answer{}, &llm.StatusError{Status: 429}, 0},
		"no answer in time":             {llm.Answer{}, context.DeadlineExceeded, want},
		"broken off":                    {llm.Answer{InputTokens: 50, OutputTokens: 3}, llm.ErrNoEnd, want},
		"an error in the middle of one": {llm.Answer{InputTokens: 50}, &llm.StatusError{Status: 529}, want},
	} {
		if got := costAtMost(q, c.a, c.err); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: %f, want %f", what, got, c.want)
		}
	}
}

// The whole way with the mock: every brief is read three times, each answer
// is kept word for word, and a text is written once for each channel of a
// brief that can be answered.
func TestARun(t *testing.T) {
	all := briefs(t)
	cities, gender := all["plain-cities"], all["unsupported-gender"]
	held := all["unsupported-social-media"]
	held.Name = "held-out"
	m, k := mock(t), &kept{}
	var said []string
	var mu sync.Mutex
	r, err := Run(context.Background(), m, config(k), []eval.Brief{cities, gender}, []eval.Brief{held}, selects(cities.Customers...), func(line string) {
		mu.Lock()
		defer mu.Unlock()
		said = append(said, line)
	})
	if err != nil || r.Unfinished != "" || len(r.Cases) != 3 {
		t.Fatalf("%+v, %v", r, err)
	}
	if r.Mode != "mock" || r.USD != 0 || r.Calls != len(k.raw) || r.InputTokens == 0 || r.OutputTokens == 0 || r.ReaderPrompt != audience.PromptVersion() || r.WriterPrompt != writer.PromptVersion() {
		t.Errorf("the report: %+v", r)
	}
	steps := map[string]int{}
	for _, raw := range k.raw {
		if !json.Valid([]byte(raw.Text)) || raw.StopReason != llm.EndTurn || raw.Error != "" {
			t.Errorf("a kept answer: %+v", raw)
		}
		steps[raw.Brief+" "+raw.Step+" "+string(rune('0'+raw.Run))]++
	}
	for _, want := range []string{"plain-cities audience 1", "plain-cities audience 2", "plain-cities audience 3", "plain-cities sms 1", "plain-cities email 1", "unsupported-gender audience 3", "held-out audience 3"} {
		if steps[want] != 1 {
			t.Errorf("%q was kept %d times", want, steps[want])
		}
	}
	if len(k.raw) != 3*3+2 {
		t.Errorf("%d calls, want three for each brief and one for each text: %v", len(k.raw), steps)
	}
	for i, want := range []struct {
		name  string
		class Class
		texts int
		apart bool
	}{{"plain-cities", RightPeople, 2, false}, {"unsupported-gender", RightMark, 0, false}, {"held-out", RightMark, 0, true}} {
		c := r.Cases[i]
		if c.Brief.Name != want.name || len(c.Scores) != 3 || c.Scores[0].Class != want.class || !c.AllRight() || !c.AllSame() || len(c.Texts) != want.texts || c.Apart != want.apart {
			t.Errorf("%s: %+v", want.name, c)
		}
	}
	if len(said) != 3 {
		t.Errorf("said %q", said)
	}

	// A mark that was missed leaves nothing open, and there is no text for
	// it all the same: a person would have had to decide first. The brief is
	// one that the mock reads without a question, and asks for a mark.
	missed := all["plain-cities"]
	missed.Table, missed.Customers, missed.Reference = "flag", nil, nil
	missed.Flag = &eval.Flag{Core: "Ankara", Within: missed.Brief, Verdicts: []string{audience.Unclear}}
	r, err = Run(context.Background(), mock(t), config(k), []eval.Brief{missed}, nil, selects(1), func(string) {})
	if err != nil || len(r.Cases) != 1 || r.Cases[0].Scores[0].Class != Missed || r.Cases[0].Texts != nil {
		t.Errorf("a brief whose mark was missed: %+v, %v", r, err)
	}
}

// One busy minute of the API is waited for, and is no failure of the model.
// An API that stays away ends the run, with a report of what there is.
func TestARunWhoseAPIFails(t *testing.T) {
	cities := briefs(t)["plain-cities"]
	other := cities
	other.Name = "the second"
	busy := &llm.StatusError{Status: 400} // not repeated by the client itself

	k, m := &kept{}, mock(t)
	m.fail = func(call int, _ llm.Request) error {
		if call <= 2 {
			return busy
		}
		return nil
	}
	cfg := config(k)
	cfg.Parallel = 1
	r, err := Run(context.Background(), m, cfg, []eval.Brief{cities}, nil, selects(cities.Customers...), func(string) {})
	if err != nil || r.Unfinished != "" || len(r.Cases) != 1 || !r.Cases[0].AllRight() || r.Calls != 7 || k.raw[0].Error == "" {
		t.Errorf("an API that comes back: %+v, %v", r, err)
	}

	k, m = &kept{}, mock(t)
	m.fail = func(call int, _ llm.Request) error {
		if call > 5 {
			return busy
		}
		return nil
	}
	cfg.Keep = k.keep
	r, err = Run(context.Background(), m, cfg, []eval.Brief{cities, other, other}, nil, selects(cities.Customers...), func(string) {})
	if err != nil || !strings.Contains(r.Unfinished, "the second") || len(r.Cases) != 1 || r.Cases[0].Brief.Name != "plain-cities" || len(r.Incomplete) != 2 || r.Incomplete[0].Brief.Name != "the second" {
		t.Errorf("an API that stays away: %+v, %v", r, err)
	}
	// Three tries of the second brief, and none of the third.
	if r.Calls != 5+3 {
		t.Errorf("%d calls, want 8: the run went on after the API was given up", r.Calls)
	}
}

// The limit ends the run before the next call, and only for calls that cost
// something.
func TestTheLimitOfARun(t *testing.T) {
	cities := briefs(t)["plain-cities"]
	k, m := &kept{}, mock(t)
	m.used = 20_000 // 0.40 USD for a reading
	cfg := config(k)
	cfg.Real, cfg.Parallel = true, 1
	r, err := Run(context.Background(), m, cfg, []eval.Brief{cities, cities}, nil, selects(cities.Customers...), func(string) {})
	if err != nil || r.Mode != "real" || r.Calls != 3 || r.USD < 1.2 || r.USD > 1.25 || !strings.Contains(r.Unfinished, "as much as they may") {
		t.Errorf("%+v, %v; want three calls and an end", r, err)
	}
	// The three readings were paid for, and are in the report. It says why
	// there is no text, and does not blame the readings for it.
	if len(r.Cases) != 1 || len(r.Cases[0].Scores) != 3 {
		t.Errorf("the brief that was read: %+v", r.Cases)
	}
	if said := r.Markdown(nil); strings.Contains(said, "without an open question.\n") && strings.Contains(said, "No text was written") || !strings.Contains(said, "The run ended before all the texts of plain-cities were written.") {
		t.Errorf("the report: %s", said)
	}
	cfg.Real = false
	if r, err = Run(context.Background(), m, cfg, []eval.Brief{cities}, nil, selects(cities.Customers...), func(string) {}); err != nil || r.Unfinished != "" || r.USD != 0 {
		t.Errorf("the mock costs nothing: %+v, %v", r, err)
	}
}

// slow answers one brief after a while, and says when it was asked about it.
type slow struct {
	llm.Model
	asked     chan struct{}
	once      sync.Once
	unlimited bool
}

func (s *slow) Ask(ctx context.Context, q llm.Request) (llm.Answer, error) {
	if _, limited := ctx.Deadline(); !limited {
		s.unlimited = true
	}
	if strings.Contains(q.User, "YAVAŞ") {
		s.once.Do(func() { close(s.asked) })
		select {
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
			return llm.Answer{}, ctx.Err()
		}
	} else {
		<-s.asked
	}
	return s.Model.Ask(ctx, q)
}

// The limit is reached while Claude still answers another brief. That call is
// paid for, so it ends and its answer is kept; no new one is made.
func TestACallOnItsWayEnds(t *testing.T) {
	first := briefs(t)["plain-cities"]
	second := first
	second.Name, second.Brief = "second", "YAVAŞ "+first.Brief
	k, m := &kept{}, mock(t)
	m.used = 1_000_000 // one answer passes the limit
	cfg := config(k)
	cfg.Real = true
	s := &slow{Model: m, asked: make(chan struct{})}
	r, err := Run(context.Background(), s, cfg, []eval.Brief{first, second}, nil, selects(first.Customers...), func(string) {})
	if err != nil || !strings.Contains(r.Unfinished, "as much as they may") || len(k.raw) != 2 {
		t.Errorf("%+v, %v, %d calls; want one for each brief", r, err, len(k.raw))
	}
	for _, raw := range k.raw {
		if raw.Error != "" || raw.Text == "" {
			t.Errorf("the call for %q was broken off: %+v", raw.Brief, raw)
		}
	}
	if s.unlimited {
		t.Error("the model was asked without a time limit")
	}
}

// An API that takes a request and says nothing is given up, asked again, and
// given up for good.
func TestAnAPIThatStaysSilent(t *testing.T) {
	cities := briefs(t)["plain-cities"]
	k := &kept{}
	cfg := config(k)
	cfg.Limit = 30 * time.Millisecond
	began := time.Now()
	r, err := Run(context.Background(), silent{}, cfg, []eval.Brief{cities}, nil, selects(), func(string) {})
	if err != nil || !strings.Contains(r.Unfinished, "deadline") || len(k.raw) != tries || time.Since(began) > 10*time.Second {
		t.Errorf("%+v, %v, %d calls after %v", r, err, len(k.raw), time.Since(began))
	}
	// Somebody stops the run before it has begun.
	over, stop := context.WithCancel(context.Background())
	stop()
	if r, err := Run(over, silent{}, cfg, []eval.Brief{cities}, nil, selects(), func(string) {}); err != nil || r.Unfinished == "" || r.Calls != 0 {
		t.Errorf("a run that was stopped: %+v, %v", r, err)
	}
}

type silent struct{}

func (silent) Ask(ctx context.Context, _ llm.Request) (llm.Answer, error) {
	<-ctx.Done()
	return llm.Answer{}, ctx.Err()
}

// A call that breaks off is paid for, and counts as dear as it can have been. With
// calls like that the limit ends the run too.
func TestABrokenCallCountsTowardsTheLimit(t *testing.T) {
	cities := briefs(t)["plain-cities"]
	k, m := &kept{}, mock(t)
	m.fail = func(int, llm.Request) error { return llm.ErrNoEnd }
	cfg := config(k)
	cfg.Real, cfg.Parallel, cfg.MaxUSD = true, 1, 0.000001
	r, err := Run(context.Background(), m, cfg, []eval.Brief{cities}, nil, selects(1), func(string) {})
	if err != nil || r.Calls != 1 || r.USD <= cfg.MaxUSD || !strings.Contains(r.Unfinished, "as much as they may") {
		t.Errorf("%d calls for %f USD, unfinished %q, %v; want the first call to end the run", r.Calls, r.USD, r.Unfinished, err)
	}
}

// Somebody stops the run while a rule is run on the database. That is no error of
// this program: there is a report of what was read, and it says that it is not whole.
func TestARunThatIsStoppedInTheDatabase(t *testing.T) {
	all := briefs(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	rules := 0
	people := func(ctx context.Context, s segment.Segment) ([]int64, error) {
		if rules++; rules <= 3 {
			return selects(1)(ctx, s) // the three readings of the first brief
		}
		stop()
		return nil, ctx.Err()
	}
	cfg := config(&kept{})
	cfg.Parallel = 1
	r, err := Run(ctx, mock(t), cfg, []eval.Brief{all["unsupported-gender"], all["plain-cities"]}, nil, people, func(string) {})
	if err != nil || len(r.Cases) != 1 || r.Cases[0].Brief.Name != "unsupported-gender" || !strings.Contains(r.Unfinished, "canceled") {
		t.Errorf("%+v, %v; want the first brief, and that the run was stopped", r, err)
	}
}

// The stop comes and the third reading is scored all the same: the brief is whole.
func TestAStopAfterTheLastReadingKeepsTheBrief(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	rules := 0
	people := func(context.Context, segment.Segment) ([]int64, error) {
		if rules++; rules == 3 {
			stop()
		}
		return []int64{1}, nil
	}
	cfg := config(&kept{})
	cfg.Parallel = 1
	r, err := Run(ctx, mock(t), cfg, []eval.Brief{briefs(t)["unsupported-gender"]}, nil, people, func(string) {})
	if err != nil || len(r.Cases) != 1 || !strings.Contains(r.Unfinished, "canceled") {
		t.Errorf("%d cases, unfinished %q, %v; want the brief with its three readings", len(r.Cases), r.Unfinished, err)
	}
}

// An answer that was paid for cannot be kept, and the limit had ended the run a
// moment before. The lost answer is what has to be told. The test is the one of a
// reviewer.
func TestALostAnswerIsNotHiddenByTheLimit(t *testing.T) {
	all := briefs(t)
	second := all["plain-cities"]
	second.Name, second.Brief = "second", "YAVAŞ "+second.Brief
	broken, firstDone := errors.New("the disk is full"), make(chan struct{})
	m := mock(t)
	m.used = 20_000 // the third reading of the first brief passes 1 USD
	m.fail = func(_ int, q llm.Request) error {
		if strings.Contains(q.User, "YAVAŞ") {
			<-firstDone                        // the first brief is whole
			time.Sleep(200 * time.Millisecond) // the third brief begins
		}
		return nil
	}
	cfg := config(&kept{}) // two briefs at the same time
	cfg.Real = true
	cfg.Keep = func(r Raw) error {
		if r.Brief == "second" {
			return broken
		}
		return nil
	}
	_, err := Run(context.Background(), m, cfg, []eval.Brief{all["unsupported-gender"], second, all["plain-cities"]}, nil, selects(1), func(string) { close(firstDone) })
	if !errors.Is(err, broken) {
		t.Errorf("the lost answer is not reported: %v", err)
	}
}

// What this program does wrong is an error and no result.
func TestARunThatCannotGoOn(t *testing.T) {
	cities := briefs(t)["plain-cities"]
	broken := errors.New("the disk is full")
	cfg := config(&kept{})
	if _, err := Run(context.Background(), mock(t), cfg, []eval.Brief{cities}, nil, func(context.Context, segment.Segment) ([]int64, error) { return nil, broken }, func(string) {}); !errors.Is(err, broken) {
		t.Errorf("a rule that cannot be run: %v", err)
	}
	m := mock(t)
	cfg.Parallel, cfg.Keep = 1, func(Raw) error { return broken }
	if _, err := Run(context.Background(), m, cfg, []eval.Brief{cities, cities}, nil, selects(1), func(string) {}); !errors.Is(err, broken) {
		t.Errorf("an answer that cannot be kept: %v", err)
	}
	// Not asked again: the answer was paid for, and the next one would be
	// lost in the same way.
	if m.calls != 1 {
		t.Errorf("%d calls after the first answer was lost", m.calls)
	}
}

// The last call that a brief needs reaches the limit. The brief is whole, and
// the run is not: the next brief was never read. The test is the AI
// review's.
func TestTheLimitOnTheLastCallOfABrief(t *testing.T) {
	all := briefs(t)
	m := mock(t)
	m.used = 20_000 // the third reading passes 1 USD
	cfg := config(&kept{})
	cfg.Real, cfg.Parallel = true, 1
	r, err := Run(context.Background(), m, cfg, []eval.Brief{all["unsupported-gender"], all["plain-cities"]}, nil, selects(1), func(string) {})
	if err != nil || len(r.Cases) != 1 || !strings.Contains(r.Unfinished, "as much as they may") {
		t.Errorf("%d cases, unfinished %q, %v", len(r.Cases), r.Unfinished, err)
	}
}
