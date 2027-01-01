package campaign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

func hashOf(brief string) string {
	sum := sha256.Sum256([]byte(brief))
	return hex.EncodeToString(sum[:])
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

// storedReading looks for an answer of the model to this very brief. The
// five versions have to be the same: an answer to another prompt, or from
// another catalogue, says what an older system would have said.
func storedReading(ctx context.Context, db Reader, ask Asker, brief string) (r audience.Reading, ok bool, err error) {
	var rule, criteria, offer, warnings []byte
	err = db.QueryRow(ctx,
		`select rule, channels, criteria, offer, warnings from segment_versions
		 where origin = 'model' and brief_hash = $1 and model = $2 and effort = $3 and prompt_version = $4
		   and schema_version = $5 and catalog_version = $6
		 order by id desc limit 1`,
		hashOf(brief), ask.As, ask.Config.Effort, audience.PromptVersion(), SchemaVersion, catalog.Version).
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
//
// A text belongs to the rule and the offer it was written for: when one of
// them is another one than before, the texts are no longer the campaign's.
// When only the channels, a warning or a decision about a phrase change,
// they stay.
func writeVersion(ctx context.Context, tx pgx.Tx, id int64, briefHash string, r audience.Reading, by *Asker, current bool) (version int64, err error) {
	parts, err := encodeVersion(r)
	if err != nil {
		return 0, err
	}
	var same bool
	err = tx.QueryRow(ctx,
		`select exists (select 1 from campaigns c join segment_versions s on s.id = c.current_segment_version_id
		                where c.id = $1 and s.rule is not distinct from $2::jsonb and s.offer = $3::jsonb)`, id, parts.rule, parts.offer).Scan(&same)
	if err != nil {
		return 0, fmt.Errorf("compare the audience of campaign %d with the one before: %w", id, err)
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
		id, briefHash, parts.rule, r.Channels, parts.criteria, parts.offer, parts.warnings, origin, model, effort, prompt, SchemaVersion, catalog.Version).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("write the audience of campaign %d: %w", id, err)
	}
	if !current {
		return version, nil
	}
	_, err = tx.Exec(ctx,
		`update campaigns set current_segment_version_id = $2,
		        current_sms_content_version_id = case when $3 then current_sms_content_version_id end,
		        current_email_content_version_id = case when $3 then current_email_content_version_id end
		 where id = $1`, id, version, same)
	if err != nil {
		return 0, fmt.Errorf("make the audience the current one of campaign %d: %w", id, err)
	}
	return version, nil
}

// encoded has the parts of a version as they are stored. rule is nil when
// there is none.
type encoded struct{ rule, criteria, offer, warnings []byte }

func encodeVersion(r audience.Reading) (e encoded, err error) {
	if r.Segment.Scope == segment.Everyone || r.Segment.Rule != nil {
		if e.rule, err = json.Marshal(r.Segment); err != nil {
			return e, fmt.Errorf("encode the rule: %w", err)
		}
	}
	if r.Phrases == nil {
		r.Phrases = []audience.Phrase{}
	}
	if r.Warnings == nil {
		r.Warnings = []audience.Warning{}
	}
	if e.criteria, err = json.Marshal(r.Phrases); err != nil {
		return e, fmt.Errorf("encode the phrases: %w", err)
	}
	if e.offer, err = json.Marshal(r.Offer); err != nil {
		return e, fmt.Errorf("encode the offer: %w", err)
	}
	if e.warnings, err = json.Marshal(r.Warnings); err != nil {
		return e, fmt.Errorf("encode the warnings: %w", err)
	}
	if holdsNUL(e.rule) || holdsNUL(e.criteria) || holdsNUL(e.offer) || holdsNUL(e.warnings) {
		return e, invalid("the audience holds a character that cannot be stored")
	}
	return e, nil
}
