package campaign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/catalog"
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
	// Stored says that the answer was given before and was not paid for again.
	Stored bool `json:"stored"`
	// Current is false when the campaign was changed while Claude answered:
	// the answer was kept, and is not the campaign's.
	Current bool `json:"current"`
	View
	// Refused and Problems say why there is no audience.
	Refused  string   `json:"refused,omitempty"`
	Problems []string `json:"problems,omitempty"`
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

func checkBrief(brief string) (string, error) {
	brief = strings.TrimSpace(brief)
	switch {
	case brief == "":
		return "", invalid("a campaign needs a brief")
	case !storable(brief):
		return "", invalid("the brief holds a character that cannot be stored")
	}
	return brief, nil
}

func hashOf(brief string) string {
	sum := sha256.Sum256([]byte(brief))
	return hex.EncodeToString(sum[:])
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

	var result audience.Result
	stored := false
	if !fresh {
		result.Reading, stored, err = storedReading(ctx, db, ask, brief)
		if err != nil {
			return Reading{}, fmt.Errorf("look for an answer to the brief of campaign %d: %w", id, err)
		}
		result.Outcome = audience.OutcomeOf(result.Reading)
	}
	if !stored {
		asking, cancel := context.WithTimeout(ctx, MaxReading)
		defer cancel()
		result, err = audience.Understand(asking, ask.Model, ask.Config, brief, func(c llm.Call) { logCall(ctx, db, ask.Log, "audience", ask.As, audience.PromptVersion(), c) })
		if err != nil {
			return Reading{}, &NoAnswer{err: err}
		}
	}
	out := Reading{Outcome: result.Outcome, Stored: stored, View: view(result.Reading, now), Refused: result.Refused, Problems: result.Problems}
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

// storedReading looks for an answer of the model to this very brief. The
// five versions have to be the same: an answer to another prompt, or from
// another catalogue, says what an older system would have said.
func storedReading(ctx context.Context, db Reader, ask Asker, brief string) (r audience.Reading, ok bool, err error) {
	if ask.Free {
		return r, false, nil
	}
	var rule, criteria, offer, warnings []byte
	err = db.QueryRow(ctx,
		`select rule, channels, criteria, offer, warnings from segment_versions
		 where origin = 'model' and brief_hash = $1 and model = $2 and effort = $3 and prompt_version = $4
		   and schema_version = $5 and catalog_version = $6
		 order by id desc limit 1`,
		hashOf(brief), ask.As, ask.Config.Effort, audience.PromptVersion(), storedAs(), catalog.Version).
		Scan(&rule, &r.Channels, &criteria, &offer, &warnings)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	err = decodeVersion(&r, rule, criteria, offer, warnings)
	return r, err == nil, err
}

// storedAs is what the column schema_version holds: the form in which a rule
// is stored, and the code that checked it. What is stored has been checked,
// so an answer that an older check let through is not used again.
func storedAs() string { return SchemaVersion + "-" + audience.ChecksVersion() }

// decodeVersion reads the parts of a stored version. No rule is a filter
// that does not say yet what it filters by.
func decodeVersion(r *audience.Reading, rule, criteria, offer, warnings []byte) error {
	r.Segment = segment.Segment{Scope: segment.Filtered}
	for _, part := range []struct {
		what string
		raw  []byte
		into any
	}{{"rule", rule, &r.Segment}, {"phrases", criteria, &r.Phrases}, {"offer", offer, &r.Offer}, {"warnings", warnings, &r.Warnings}} {
		if part.raw == nil {
			continue
		}
		if err := json.Unmarshal(part.raw, part.into); err != nil {
			return fmt.Errorf("the stored %s cannot be read: %w", part.what, err)
		}
	}
	return nil
}

// writeVersion writes an audience as a new version, and makes it the
// campaign's when current is set. by is the model that wrote it, or nil for
// a person.
func writeVersion(ctx context.Context, tx pgx.Tx, id int64, briefHash string, r audience.Reading, by *Asker, current bool) (version int64, err error) {
	var rule []byte
	if r.Segment.Scope == segment.Everyone || r.Segment.Rule != nil {
		if rule, err = json.Marshal(r.Segment); err != nil {
			return 0, fmt.Errorf("encode the rule: %w", err)
		}
	}
	if r.Phrases == nil {
		r.Phrases = []audience.Phrase{}
	}
	if r.Warnings == nil {
		r.Warnings = []audience.Warning{}
	}
	criteria, err := json.Marshal(r.Phrases)
	if err != nil {
		return 0, fmt.Errorf("encode the phrases: %w", err)
	}
	offer, err := json.Marshal(r.Offer)
	if err != nil {
		return 0, fmt.Errorf("encode the offer: %w", err)
	}
	warnings, err := json.Marshal(r.Warnings)
	if err != nil {
		return 0, fmt.Errorf("encode the warnings: %w", err)
	}
	if holdsNUL(rule) || holdsNUL(criteria) || holdsNUL(offer) || holdsNUL(warnings) {
		return 0, invalid("the audience holds a character that cannot be stored")
	}

	origin := "human"
	var model, effort, prompt *string
	if by != nil {
		version := audience.PromptVersion()
		origin, model, effort, prompt = "model", &by.As, &by.Config.Effort, &version
	}
	err = tx.QueryRow(ctx,
		`insert into segment_versions (campaign_id, brief_hash, rule, channels, criteria, offer, warnings, origin,
		                               model, effort, prompt_version, schema_version, catalog_version)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) returning id`,
		id, briefHash, rule, r.Channels, criteria, offer, warnings, origin, model, effort, prompt, storedAs(), catalog.Version).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("write the audience of campaign %d: %w", id, err)
	}
	if !current {
		return version, nil
	}
	// The texts stay the campaign's, also when they were written for another
	// rule: they are stale then, and the review asks about them.
	if _, err := tx.Exec(ctx, "update campaigns set current_segment_version_id = $2 where id = $1", id, version); err != nil {
		return 0, fmt.Errorf("make the audience the current one of campaign %d: %w", id, err)
	}
	return version, nil
}

// currentReading returns the audience a draft has now, for the brief it has
// now, and the id of its version. Without one the id is 0.
func currentReading(ctx context.Context, tx pgx.Tx, id int64, brief string) (r audience.Reading, version int64, err error) {
	var rule, criteria, offer, warnings []byte
	err = tx.QueryRow(ctx,
		`select s.id, s.rule, s.channels, s.criteria, s.offer, s.warnings from campaigns c
		 join segment_versions s on s.id = c.current_segment_version_id
		 where c.id = $1 and s.brief_hash = $2`, id, hashOf(brief)).
		Scan(&version, &rule, &r.Channels, &criteria, &offer, &warnings)
	if errors.Is(err, pgx.ErrNoRows) {
		return audience.Reading{}, 0, nil
	}
	if err != nil {
		return r, 0, fmt.Errorf("read the audience of campaign %d: %w", id, err)
	}
	if err := decodeVersion(&r, rule, criteria, offer, warnings); err != nil {
		return r, 0, fmt.Errorf("campaign %d: %w", id, err)
	}
	return r, version, nil
}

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
