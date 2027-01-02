package evalrun

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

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

// Run measures the cases and the ones that were kept apart. say gets a line
// for each brief that is done.
func Run(ctx context.Context, m llm.Model, cfg Config, cases, apart []eval.Brief, people People, say func(string)) (*Report, error) {
	all := make([]Case, 0, len(cases)+len(apart))
	for i, b := range slices.Concat(cases, apart) {
		all = append(all, Case{Brief: b, Apart: i >= len(cases)})
	}
	r := &run{cfg: cfg, model: m, people: people, report: newReport(cfg)}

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
			r.one(ctx, &all[i], say)
		}()
	}
	working.Wait()
	if r.why == nil {
		r.why = ctx.Err() // stopped before a brief had begun
	}
	return r.finish(all)
}

func newReport(cfg Config) *Report {
	report := &Report{
		Mode: "mock", StartedAt: time.Now(), Runs: cfg.Runs,
		Reader: cfg.Reader.Model + ", effort " + cfg.Reader.Effort, ReaderPrompt: audience.PromptVersion(),
		Writer: cfg.Writer.Model + ", effort " + cfg.Writer.Effort, WriterPrompt: writer.PromptVersion(),
	}
	if cfg.Real {
		report.Mode = "real"
	}
	return report
}

// run is what the briefs that are measured at the same time share.
type run struct {
	cfg    Config
	model  llm.Model
	people People

	mu     sync.Mutex
	report *Report
	why    error // why no more calls are made
}

// errSpent ends a run whose limit is reached, and errOver is what every other
// brief gets once a run has ended.
var (
	errSpent = errors.New("the calls have cost as much as they may")
	errOver  = errors.New("the run has ended")
)

// end says that no more calls are made, and why. Calls that are on their way are
// not broken off: they are paid for.
func (r *run) end(why error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.because(why)
}

// because is end for whoever holds the lock. The first reason stays, but an
// error of this program is told in any case: with "the limit is reached" nobody
// would learn that an answer that was paid for is lost.
func (r *run) because(why error) {
	var broken *brokenError
	if r.why == nil || errors.As(why, &broken) && !errors.As(r.why, &broken) {
		r.why = why
	}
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

// one measures one brief, unless the run has ended.
func (r *run) one(ctx context.Context, c *Case, say func(string)) {
	if err := r.mayAsk(ctx); err != nil {
		// The last call of the brief before may have been the one
		// that reached the limit, and nobody has said so yet.
		r.end(err)
		return
	}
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
}

// measure reads a brief as often as the run wants, and has its texts written.
func (r *run) measure(ctx context.Context, c *Case) error {
	reading, err := r.read(ctx, c)
	// No text is written for a brief that somebody has to decide about.
	if err != nil || c.Brief.Table != eval.Answerable || reading == nil {
		return err
	}
	return r.write(ctx, c, *reading)
}

// read scores the readings of a brief, and returns the first that a text can be
// written for.
func (r *run) read(ctx context.Context, c *Case) (reading *audience.Reading, err error) {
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
			return nil, err
		}
		s, err := score(ctx, c.Brief, result, r.people)
		switch {
		case err != nil && ctx.Err() != nil:
			return nil, ctx.Err() // stopped, and no error of this program
		case err != nil:
			return nil, &brokenError{fmt.Errorf("score a reading: %w", err)}
		}
		c.Scores = append(c.Scores, s)
		if reading == nil && result.Outcome == audience.Ready {
			reading = &result.Reading
		}
	}
	return reading, nil
}

// write has a text written for each channel of a reading.
func (r *run) write(ctx context.Context, c *Case, reading audience.Reading) error {
	for _, channel := range reading.Channels {
		m := &meter{run: r, at: Raw{Brief: c.Brief.Name, Step: channel, Run: 1}}
		order := writer.OrderFor(channel, reading, segment.Sentence(reading.Segment, eval.AsOf), names())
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
	// An offer without a value, or with words besides, can be said in many
	// ways, so a person looks for it and not the code.
	if d := b.Offer.Discount; d != "" && (len(audience.OfferValues(audience.Offer{Discount: d})) == 0 || wordsBeside(d)) {
		t.ToFind = strings.TrimSpace(d) // as the comparison does
	}
	says := map[string]string{content.NotOffered: "says ", content.OfferLeft: "does not say ", content.PhoneInIt: "has the telephone number "}
	for _, o := range content.Compare(w.Text, audience.Offer(b.Offer)) {
		if o.Code != content.OfferLeft || o.Value != t.ToFind {
			t.Offer = append(t.Offer, says[o.Code]+o.Value)
		}
	}
	return t
}

// wordsBeside says whether a discount has words that promise something besides
// its amounts: "kargo bedava", and "%10 ve kahve ikramı". "%10 indirim" has none.
func wordsBeside(discount string) bool {
	words := strings.FieldsFunc(audience.WithoutAmounts(discount), func(r rune) bool { return !unicode.IsLetter(r) })
	return slices.ContainsFunc(words, func(w string) bool {
		w = strings.ToLower(strings.NewReplacer("İ", "i", "I", "ı").Replace(w))
		return !slices.Contains([]string{"ve", "lik", "lık", "luk", "lük"}, w) && !strings.HasPrefix(w, "indirim")
	})
}

// finish ends the report with the briefs that were read as often as they
// should be.
func (r *run) finish(all []Case) (*Report, error) {
	report := r.report
	report.EndedAt = time.Now()
	var broken *brokenError
	if errors.As(r.why, &broken) {
		return report, r.why
	}
	if r.why != nil {
		report.Unfinished = r.why.Error()
	}
	for _, c := range all {
		// A brief that was not read as often as the others is not scored.
		if len(c.Scores) == r.cfg.Runs {
			report.Cases = append(report.Cases, c)
		} else {
			report.Incomplete = append(report.Incomplete, c)
		}
	}
	return report, nil
}
