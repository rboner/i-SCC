package campaign

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// ErrMoved: what the caller saw is not what the campaign has any more.
var ErrMoved = errors.New("the campaign was changed in the meantime: look at it again")

// Pool is what the calls need that ask Claude: they are long, and hold no
// transaction and no lock while they wait.
type Pool interface {
	DB
	Reader
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Reading is what came of having a brief read.
type Reading struct {
	Outcome audience.Outcome `json:"outcome"`
	// Version is the version of the audience that was written. It is 0 when
	// there was nothing to write.
	Version int64 `json:"version,omitempty"`
	// Brief is the brief that was read. Somebody can have saved another one by then.
	Brief string `json:"brief"`
	// Stored says that the answer was given before and was not paid for again.
	Stored bool `json:"stored"`
	// Current is false when the campaign was changed while Claude answered:
	// the answer was kept, and is not the campaign's.
	Current bool `json:"current"`
	View
	// Refused and Problems say why there is no audience.
	Refused  string   `json:"refused,omitempty"`
	Problems []string `json:"problems,omitempty"`
	// Cause is one word for why an answer could not be used, for a page to go
	// by: "cut_off" when it was longer than its limit.
	Cause string `json:"cause,omitempty"`
}

// View is an audience as a person sees it.
type View struct {
	// Rule is the rule in words.
	Rule string `json:"rule"`
	// Conditions has each condition in words, by its id: what a phrase of
	// the brief became.
	Conditions map[string]string `json:"conditions"`
	// Segment is the rule itself.
	Segment  segment.Segment    `json:"segment"`
	Channels []string           `json:"channels"`
	Phrases  []Phrase           `json:"criteria"`
	Offer    audience.Offer     `json:"offer"`
	Warnings []audience.Warning `json:"warnings"`
}

// Phrase is a phrase of the brief, and whether it waits for a decision.
type Phrase struct {
	audience.Phrase
	Open bool `json:"open"`
}

func view(r audience.Reading, now time.Time) View {
	v := View{Segment: r.Segment, Channels: r.Channels, Offer: r.Offer, Warnings: r.Warnings, Phrases: []Phrase{}, Conditions: map[string]string{}}
	// An empty list is one, and not null, also when there was no answer.
	if v.Channels == nil {
		v.Channels = []string{}
	}
	if v.Warnings == nil {
		v.Warnings = []audience.Warning{}
	}
	for _, p := range r.Phrases {
		v.Phrases = append(v.Phrases, Phrase{Phrase: p, Open: len(audience.Open([]audience.Phrase{p}, r.Segment)) > 0})
	}
	if r.Segment.Scope == segment.Everyone || r.Segment.Rule != nil {
		v.Rule = segment.Sentence(r.Segment, now)
	}
	if r.Segment.Scope == segment.Everyone {
		v.Conditions[audience.EveryoneID] = v.Rule
	} else if r.Segment.Rule != nil {
		for _, c := range r.Segment.Rule.Conditions {
			v.Conditions[c.ID] = segment.ConditionSentence(c, now)
		}
	}
	return v
}

// Asker is Claude, and what is asked of it.
type Asker struct {
	Model  llm.Model
	Config audience.Config
	// Log gets what is no error of a request, and may be nil.
	Log *slog.Logger
	// As is the name of the model in the database. It is the name of the
	// real model, or "mock", so that an answer of the mock is never taken
	// for one of Claude.
	As string
	// Free says that an answer costs nothing. It is then asked for every
	// time: what the stand-in understands changes with its code.
	Free bool
}

// SetBrief gives a draft another brief. What was worked out from the old one
// is no longer the campaign's: neither the audience nor the texts.
func SetBrief(ctx context.Context, db DB, id int64, brief string) error {
	brief, err := checkBrief(brief)
	if err != nil {
		return err
	}
	return within(ctx, db, func(tx pgx.Tx) error {
		before, err := draft(ctx, tx, id)
		if err != nil || before == brief {
			return err
		}
		_, err = tx.Exec(ctx,
			`update campaigns set brief = $2, current_segment_version_id = null,
			        current_sms_content_version_id = null, current_email_content_version_id = null where id = $1`, id, brief)
		if err != nil {
			return fmt.Errorf("write the brief of campaign %d: %w", id, err)
		}
		return nil
	})
}

// MaxBrief is the most characters a brief may have, about a page. Each one is
// paid for with every call to Claude, and the work of finding the phrases in a
// brief grows with the square of its length when they repeat.
const MaxBrief = 2000

func checkBrief(brief string) (string, error) {
	brief = strings.TrimSpace(brief)
	switch letters := utf8.RuneCountInString(brief); {
	case brief == "":
		return "", invalid("a campaign needs a brief")
	case letters > MaxBrief:
		return "", invalid("the brief has %d characters, and %d are the most", letters, MaxBrief)
	case !storable(brief):
		return "", invalid("the brief holds a character that cannot be stored")
	}
	return brief, nil
}

// MaxReading is how long the reading of a brief may take, with its repeat
// and its correction. Without a limit an API that takes a request and never
// answers would keep it for as long as somebody waits.
const MaxReading = 3 * time.Minute

// ReadBrief has the brief of a draft read and makes what it says about the
// audience the campaign's. An answer that was given to the same brief, by
// the same model with the same prompt and the same catalogue, is used again
// unless fresh is set.
//
// No lock is held while Claude answers. When it has, the campaign is looked
// at again: with another brief, or an audience or a text that somebody wrote
// in the meantime, the answer is kept and does not become the campaign's. A late
// answer never takes the place of what a person wrote after it was asked for.
func ReadBrief(ctx context.Context, db Pool, ask Asker, id int64, fresh bool, now time.Time) (Reading, error) {
	var brief, status string
	var before current
	err := db.QueryRow(ctx, "select brief, status, "+currentColumns+" from campaigns where id = $1", id).
		Scan(&brief, &status, &before.segment, &before.sms, &before.email)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Reading{}, ErrNotFound
	case err != nil:
		return Reading{}, fmt.Errorf("read campaign %d: %w", id, err)
	case status != "draft":
		return Reading{}, ErrApproved
	}
	result, stored, err := ask.read(ctx, db, id, brief, fresh)
	if err != nil {
		return Reading{}, err
	}
	out := Reading{Outcome: result.Outcome, Stored: stored, View: view(result.Reading, now), Refused: result.Refused, Problems: result.Problems, Cause: result.Cause}
	out.Brief = brief
	switch result.Outcome {
	case audience.Refused, audience.Unusable, audience.Failed:
		// There is nothing the campaign could use, and nothing that came too
		// late for it either.
		out.Current = true
		return out, nil
	}

	err = within(ctx, db, func(tx pgx.Tx) error {
		nowBrief, err := draft(ctx, tx, id)
		if err != nil {
			return err
		}
		var now current
		if err := tx.QueryRow(ctx, "select "+currentColumns+" from campaigns where id = $1", id).Scan(&now.segment, &now.sms, &now.email); err != nil {
			return fmt.Errorf("read the audience of campaign %d: %w", id, err)
		}
		out.Current = nowBrief == brief && now.same(before)
		out.Version, err = writeVersion(ctx, tx, id, hashOf(brief), result.Reading, &ask, out.Current)
		return err
	})
	return out, err
}

// read returns the answer to a brief: one that is stored, unless fresh is set,
// or a new one.
func (ask Asker) read(ctx context.Context, db Pool, id int64, brief string, fresh bool) (result audience.Result, stored bool, err error) {
	if !fresh {
		result.Reading, stored, err = storedReading(ctx, db, ask, brief)
		if err != nil {
			return result, false, fmt.Errorf("look for an answer to the brief of campaign %d: %w", id, err)
		}
		if stored {
			result.Outcome = audience.OutcomeOf(result.Reading)
			return result, true, nil
		}
	}
	asking, cancel := context.WithTimeout(ctx, MaxReading)
	defer cancel()
	result, err = audience.Understand(asking, ask.Model, ask.Config, brief, func(c llm.Call) { logCall(ctx, db, ask.Log, "audience", ask.As, audience.PromptVersion(), c) })
	if err != nil {
		return result, false, &NoAnswer{err: err}
	}
	return result, false, nil
}

// current is what a campaign has at one moment: its audience and its texts,
// each by the id of its version.
type current struct{ segment, sms, email *int64 }

const currentColumns = "current_segment_version_id, current_sms_content_version_id, current_email_content_version_id"

func (c current) same(d current) bool {
	equal := func(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	return equal(c.segment, d.segment) && equal(c.sms, d.sms) && equal(c.email, d.email)
}

// NoAnswer is a question to Claude that got no answer.
type NoAnswer struct{ err error }

func (e *NoAnswer) Error() string { return "Claude did not answer: " + e.err.Error() }

func (e *NoAnswer) Unwrap() error { return e.err }

// DropPhrase goes on without an open phrase of the brief: a person has seen
// that it cannot be a condition and wants the campaign all the same. version
// is the audience the person looked at, and index the place of the phrase in
// it.
//
// A condition that only this phrase asked for goes with it. When nothing is
// left to filter by and nothing is open any more, the audience is every
// customer, and the approval asks for a word about that of its own.
func DropPhrase(ctx context.Context, db DB, id, version int64, index int, now time.Time) (int64, View, error) {
	var written int64
	var after audience.Reading
	err := within(ctx, db, func(tx pgx.Tx) error {
		brief, err := draft(ctx, tx, id)
		if err != nil {
			return err
		}
		r, at, err := currentReading(ctx, tx, id, brief)
		switch {
		case err != nil:
			return err
		case at == 0 || at != version:
			return ErrMoved
		case index < 0 || index >= len(r.Phrases):
			return invalid("there is no phrase %d", index)
		}
		dropped, ok := audience.Drop(r, index)
		if !ok {
			return invalid("the phrase %q waits for no decision", r.Phrases[index].Text)
		}
		after = dropped
		written, err = writeVersion(ctx, tx, id, hashOf(brief), after, nil, true)
		return err
	})
	if err != nil {
		return 0, View{}, err
	}
	return written, view(after, now), nil
}

// logCall writes one call to the model into llm_calls. The table is for
// counting, and a row that cannot be written is no reason to throw an answer
// away. It is written also when the caller has gone in the meantime: the
// call was made and paid for.
func logCall(ctx context.Context, db Pool, log *slog.Logger, step, model, prompt string, c llm.Call) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var stop *string
	if c.StopReason != "" {
		stop = &c.StopReason
	}
	if c.Codes == nil {
		c.Codes = []string{}
	}
	_, err := db.Exec(ctx,
		`insert into llm_calls (step, model, prompt_version, attempt, stop_reason, error_codes, input_tokens, output_tokens, latency_ms)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		step, model, prompt, c.Attempt, stop, c.Codes, c.InputTokens, c.OutputTokens, c.Took.Milliseconds())
	if err != nil && log != nil {
		log.Warn("a call to the model was not written down", "error", err)
	}
}
