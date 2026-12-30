package campaign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// SchemaVersion is the version of the form in which a rule is stored: the
// whole segment, its scope and its rule, as the rule language writes it.
const SchemaVersion = "1"

// SetSegment gives a draft the rule of its audience and the channels it goes
// out on, as a new version, and returns the id of that version and the rule
// in words. A rule that the rule language does not accept is Invalid.
//
// A text belongs to the audience it was written for: when the rule is
// another one than before, the texts are no longer the campaign's. When only
// the channels change, they stay.
func SetSegment(ctx context.Context, db DB, id int64, s segment.Segment, channels []string, now time.Time) (version int64, sentence string, err error) {
	checked, problems := segment.Check(s)
	if len(problems) > 0 {
		return 0, "", refused(problems)
	}
	channels, err = knownChannels(channels)
	if err != nil {
		return 0, "", err
	}
	rule, err := encodeRule(checked)
	if err != nil {
		return 0, "", err
	}
	err = within(ctx, db, func(tx pgx.Tx) error {
		brief, err := draft(ctx, tx, id)
		if err != nil {
			return err
		}
		version, err = writeRule(ctx, tx, id, brief, rule, channels)
		return err
	})
	if err != nil {
		return 0, "", err
	}
	return version, segment.Sentence(checked, now), nil
}

// refused is a rule that the rule language does not accept.
func refused(problems []segment.Problem) error {
	wrong := &Invalid{}
	for _, p := range problems {
		wrong.Problems = append(wrong.Problems, p.String())
	}
	return wrong
}

// encodeRule returns a rule as it is stored.
func encodeRule(checked segment.Segment) ([]byte, error) {
	rule, err := json.Marshal(checked)
	if err != nil {
		return nil, fmt.Errorf("encode the rule: %w", err)
	}
	if holdsNUL(rule) {
		return nil, invalid("the rule holds a character that cannot be stored")
	}
	return rule, nil
}

// writeRule adds a version of the rule and makes it the current one. The texts
// stay the campaign's when it is the same rule as before.
func writeRule(ctx context.Context, tx pgx.Tx, id int64, brief string, rule []byte, channels []string) (version int64, err error) {
	var sameRule bool
	err = tx.QueryRow(ctx,
		`select exists (select 1 from campaigns c join segment_versions s on s.id = c.current_segment_version_id
		                where c.id = $1 and s.rule = $2::jsonb and s.offer = '{}'::jsonb)`, id, rule).Scan(&sameRule)
	if err != nil {
		return 0, fmt.Errorf("compare the rule of campaign %d with the one before: %w", id, err)
	}
	hash := sha256.Sum256([]byte(brief))
	err = tx.QueryRow(ctx,
		`insert into segment_versions (campaign_id, brief_hash, rule, channels, criteria, offer, origin, schema_version, catalog_version)
		 values ($1, $2, $3, $4, '[]', '{}', 'human', $5, $6) returning id`,
		id, hex.EncodeToString(hash[:]), rule, channels, SchemaVersion, catalog.Version).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("write the rule of campaign %d: %w", id, err)
	}
	_, err = tx.Exec(ctx,
		`update campaigns set current_segment_version_id = $2,
		        current_sms_content_version_id = case when $3 then current_sms_content_version_id end,
		        current_email_content_version_id = case when $3 then current_email_content_version_id end
		 where id = $1`, id, version, sameRule)
	if err != nil {
		return 0, fmt.Errorf("make the rule the current one of campaign %d: %w", id, err)
	}
	return version, nil
}

// knownChannels returns the channels in a fixed order, each once.
func knownChannels(channels []string) ([]string, error) {
	var known []string
	for _, channel := range []string{broker.SMS, broker.Email} {
		if slices.Contains(channels, channel) {
			known = append(known, channel)
		}
	}
	for _, channel := range channels {
		if channel != broker.SMS && channel != broker.Email {
			return nil, invalid("%q is not a channel: a campaign goes out by sms, by email or by both", channel)
		}
	}
	if len(known) == 0 {
		return nil, invalid("a campaign needs a channel: sms, email or both")
	}
	return known, nil
}
