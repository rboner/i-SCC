package evalrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/content"
	"github.com/rboner/i-SCC/backend/internal/eval"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/seed"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// Config says what is measured and how much it may cost.
type Config struct {
	// Real says that Claude answers. Only then a call costs something.
	Real   bool
	Reader audience.Config
	Writer writer.Config
	// Runs is how often each brief is read.
	Runs int
	// MaxUSD ends the run when its calls have cost that much. What was
	// measured until then is reported, and that it is not all. The calls that
	// are on their way at that moment still end, so it can be a little more.
	MaxUSD float64
	// Parallel is how many briefs are measured at the same time.
	Parallel int
	// Pause is the wait before a brief is read again after the API failed.
	Pause time.Duration
	// Limit is how long one reading or one text may take, with its repeat
	// and its correction. An API that takes a request and then says nothing
	// would hold the run for ever.
	Limit time.Duration
	// Keep gets every answer word for word, as soon as it is there. It is
	// called by one goroutine at a time.
	Keep func(Raw) error
}

// names are the names the length of a text is measured with: none, a short
// one, and the longest ones of the made-up customers.
func names() []string { return append([]string{"", "Ayşe"}, seed.LongFirstNames...) }

// Raw is one call to the model and its answer, word for word.
type Raw struct {
	Brief string `json:"brief"`
	// Step is audience, sms or email.
	Step string `json:"step"`
	// Run is the number of the reading, from 1.
	Run          int    `json:"run"`
	Model        string `json:"model"`
	StopReason   string `json:"stop_reason"`
	Text         string `json:"text"`
	Error        string `json:"error,omitempty"`
	InputTokens  int64  `json:"input_tokens"`
	CachedTokens int64  `json:"cached_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Milliseconds int64  `json:"milliseconds"`
}

// Case is one brief and all its readings.
type Case struct {
	Brief eval.Brief `json:"brief"`
	// Apart is set for a brief that was kept out of the repository.
	Apart  bool    `json:"apart,omitempty"`
	Scores []Score `json:"scores"`
	// Texts are written once, for the first reading that leaves nothing open.
	Texts []Text `json:"texts,omitempty"`
	// Cut says that the run ended before the texts were all written.
	Cut bool `json:"cut,omitempty"`
}

// AllRight says whether every reading was right, and AllSame whether they
// all came to the same. To be steady is not to be right.
func (c Case) AllRight() bool {
	return !slices.ContainsFunc(c.Scores, func(s Score) bool { return !s.Class.Right() })
}

// AllSame is described with AllRight.
func (c Case) AllSame() bool {
	return !slices.ContainsFunc(c.Scores, func(s Score) bool { return !s.sameAs(c.Scores[0]) })
}

// Text is one text and what the code found in it.
type Text struct {
	Channel string         `json:"channel"`
	Outcome writer.Outcome `json:"outcome"`
	Subject string         `json:"subject,omitempty"`
	Body    string         `json:"body,omitempty"`
	// Calls is how many it took. One more than the first is a correction, or
	// a repeat of an answer that did not arrive whole.
	Calls int `json:"calls"`
	// Problems are the rules it breaks, for a text that could not be sent.
	Problems []string `json:"problems,omitempty"`
	// Offer is what it says otherwise than the offer that is written down in
	// the case. That is not the offer the model read.
	Offer []string `json:"offer,omitempty"`
	// ToFind is an offer without a number or a code, such as free shipping.
	// It can be said in many ways, so a person has to look for it.
	ToFind string `json:"to_find,omitempty"`
}

// Report is a whole run.
type Report struct {
	Mode         string    `json:"mode"`
	StartedAt    time.Time `json:"started_at"`
	EndedAt      time.Time `json:"ended_at"`
	Reader       string    `json:"reader"`
	Writer       string    `json:"writer"`
	ReaderPrompt string    `json:"reader_prompt"`
	WriterPrompt string    `json:"writer_prompt"`
	Runs         int       `json:"runs"`
	Cases        []Case    `json:"cases"`
	Neighbours   int       `json:"neighbours"`
	Same         int       `json:"same_neighbours"`
	Calls        int       `json:"calls"`
	InputTokens  int64     `json:"input_tokens"`
	CachedTokens int64     `json:"cached_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	USD          float64   `json:"usd"`
	// Unfinished says why not everything was measured.
	Unfinished string `json:"unfinished,omitempty"`
	// Incomplete has the briefs that were not read as often as the others.
	// They are in no sum, and what was seen of them is not hidden.
	Incomplete []Case `json:"incomplete,omitempty"`
}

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

// errSpent ends a run whose limit is reached, and errOver is what every other
// brief gets once a run has ended.
var (
	errSpent = errors.New("the calls have cost as much as they may")
	errOver  = errors.New("the run has ended")
)

// run is what the briefs that are measured at the same time share.
type run struct {
	cfg    Config
	model  llm.Model
	people People

	mu     sync.Mutex
	report *Report
	why    error // why no more calls are made
}

// end says that no more calls are made, and why. The first reason stays.
// Calls that are on their way are not broken off: they are paid for.
func (r *run) end(why error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.why == nil {
		r.why = why
	}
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

// mayAsk says why no more calls are made, when that is so.
func (r *run) mayAsk(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case r.why != nil:
		return errOver
	case r.cfg.Real && r.report.USD >= r.cfg.MaxUSD:
		return errSpent
	}
	return nil
}

// brokenError is an error of this program. An error of the model ends the
// run too, but with a report of what was measured and paid for until then.
type brokenError struct{ err error }

func (e *brokenError) Error() string { return e.err.Error() }
func (e *brokenError) Unwrap() error { return e.err }

// Run measures the cases and the ones that were kept apart. say gets a line
// for each brief that is done.
func Run(ctx context.Context, m llm.Model, cfg Config, cases, apart []eval.Brief, people People, say func(string)) (*Report, error) {
	report := &Report{
		Mode: "mock", StartedAt: time.Now(), Runs: cfg.Runs,
		Reader: cfg.Reader.Model + ", effort " + cfg.Reader.Effort, ReaderPrompt: audience.PromptVersion(),
		Writer: cfg.Writer.Model + ", effort " + cfg.Writer.Effort, WriterPrompt: writer.PromptVersion(),
	}
	if cfg.Real {
		report.Mode = "real"
	}
	all := make([]Case, 0, len(cases)+len(apart))
	for i, b := range slices.Concat(cases, apart) {
		all = append(all, Case{Brief: b, Apart: i >= len(cases)})
	}
	r := &run{cfg: cfg, model: m, people: people, report: report}

	// The first error ends the run for the others too: the limit is reached
	// for all of them, and an API that fails three times will fail for the
	// next brief as well.
	places := make(chan struct{}, max(cfg.Parallel, 1))
	var working sync.WaitGroup
	for i := range all {
		working.Add(1)
		places <- struct{}{}
		go func() {
			defer func() { <-places; working.Done() }()
			if err := r.mayAsk(ctx); err != nil {
				// The last call of the brief before may have been the one
				// that reached the limit, and nobody has said so yet.
				r.end(err)
				return
			}
			c := &all[i]
			if err := r.measure(ctx, c); err != nil {
				// Only the texts can be missing from a brief with all its readings.
				c.Cut = true
				r.end(fmt.Errorf("%s: %w", c.Brief.Name, err))
				return
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			classes := make([]string, len(c.Scores))
			for i, s := range c.Scores {
				classes[i] = string(s.Class)
			}
			say(c.Brief.Name + ": " + strings.Join(classes, ", "))
		}()
	}
	working.Wait()
	report.EndedAt = time.Now()

	if r.why == nil {
		r.why = ctx.Err() // stopped before a brief had begun
	}
	var broken *brokenError
	if errors.As(r.why, &broken) {
		return report, r.why
	}
	if r.why != nil {
		report.Unfinished = r.why.Error()
	}
	for _, c := range all {
		// A brief that was not read as often as the others is not scored.
		if len(c.Scores) == cfg.Runs {
			report.Cases = append(report.Cases, c)
		} else {
			report.Incomplete = append(report.Incomplete, c)
		}
	}
	return report, nil
}

// tries is how often one reading is begun when the API fails. A run asks for
// a quarter of an hour, and one busy minute is no reason to throw it away.
const tries = 3

// again calls ask until the API answers, tries times at most, each with a
// time limit of its own.
func (r *run) again(ctx context.Context, ask func(context.Context) error) error {
	for try := 1; ; try++ {
		limited, cancel := context.WithTimeout(ctx, r.cfg.Limit)
		err := ask(limited)
		cancel()
		var broken *brokenError
		if err == nil || try == tries || ctx.Err() != nil || errors.Is(err, errSpent) || errors.Is(err, errOver) || errors.As(err, &broken) {
			return err
		}
		select {
		case <-time.After(time.Duration(try) * r.cfg.Pause):
		case <-ctx.Done():
			return err
		}
	}
}

func (r *run) measure(ctx context.Context, c *Case) error {
	var reading *audience.Reading // the first that a text can be written for
	for n := 1; n <= r.cfg.Runs; n++ {
		// Straight to the model. The application keeps its answers, and three
		// readings of one kept answer would measure nothing.
		m := &meter{run: r, at: Raw{Brief: c.Brief.Name, Step: "audience", Run: n}}
		var result audience.Result
		err := r.again(ctx, func(ctx context.Context) (err error) {
			result, err = audience.Understand(ctx, m, r.cfg.Reader, c.Brief.Brief, func(llm.Call) {})
			return err
		})
		if err != nil {
			return err
		}
		s, err := score(ctx, c.Brief, result, r.people)
		if err != nil {
			return &brokenError{fmt.Errorf("score a reading: %w", err)}
		}
		c.Scores = append(c.Scores, s)
		if reading == nil && result.Outcome == audience.Ready {
			reading = &result.Reading
		}
	}
	// No text is written for a brief that somebody has to decide about.
	if c.Brief.Table != eval.Answerable || reading == nil {
		return nil
	}
	for _, channel := range reading.Channels {
		m := &meter{run: r, at: Raw{Brief: c.Brief.Name, Step: channel, Run: 1}}
		order := writer.OrderFor(channel, *reading, segment.Sentence(reading.Segment, eval.AsOf), names())
		var written writer.Result
		err := r.again(ctx, func(ctx context.Context) (err error) {
			m.calls = 0
			written, err = writer.Write(ctx, m, r.cfg.Writer, order, names(), func(writer.Event) {}, func(llm.Call) {})
			return err
		})
		if err != nil {
			return err
		}
		c.Texts = append(c.Texts, judge(c.Brief, channel, written, m.calls))
	}
	return nil
}

// judge holds a text against the offer that is written down in the case.
func judge(b eval.Brief, channel string, w writer.Result, calls int) Text {
	t := Text{Channel: channel, Outcome: w.Outcome, Subject: w.Text.Subject, Body: w.Text.Body, Calls: calls}
	for _, p := range w.Problems {
		t.Problems = append(t.Problems, p.Text)
	}
	if t.Body == "" {
		t.Problems = append(t.Problems, strings.TrimSpace(w.Refused+" "+w.Reason))
		return t
	}
	// An offer without a value can be said in many words, so a person looks
	// for it and not the code.
	if b.Offer.Discount != "" && len(audience.OfferValues(audience.Offer{Discount: b.Offer.Discount})) == 0 {
		t.ToFind = b.Offer.Discount
	}
	says := map[string]string{content.NotOffered: "says ", content.OfferLeft: "does not say ", content.PhoneInIt: "has the telephone number "}
	for _, o := range content.Compare(w.Text, audience.Offer(b.Offer)) {
		if o.Code != content.OfferLeft || o.Value != t.ToFind {
			t.Offer = append(t.Offer, says[o.Code]+o.Value)
		}
	}
	return t
}
