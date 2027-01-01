package campaign

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/content"
)

// SetContent gives a draft its text for one channel, as a new version that
// belongs to the current rule. An e-mail has a subject, an SMS has none.
//
// It passes the same rules as a text of the model, measured for the people
// the rule selects now. A text that breaks one is not stored.
func SetContent(ctx context.Context, db DB, id int64, channel, subject, body string, now time.Time) (version int64, err error) {
	if channel != broker.SMS && channel != broker.Email {
		return 0, invalid("%q is not a channel", channel)
	}
	text := content.Tidy(content.Text{Channel: channel, Subject: subject, Body: body})
	err = within(ctx, db, func(tx pgx.Tx) error {
		if _, err := draft(ctx, tx, id); err != nil {
			return err
		}
		segmentVersion, err := versionFor(ctx, tx, id, channel)
		if err != nil {
			return err
		}
		names, err := namesNow(ctx, tx, id, channel, now)
		if err != nil {
			return err
		}
		if err := asInvalid(content.Check(text, names)); err != nil {
			return err
		}
		version, err = writeContent(ctx, tx, id, segmentVersion, text, names)
		return err
	})
	return version, err
}

// versionFor returns the version of the rule that a text for a channel is
// written for: the current one, which has to go out on that channel.
func versionFor(ctx context.Context, tx pgx.Tx, id int64, channel string) (int64, error) {
	var version *int64
	var channels []string
	err := tx.QueryRow(ctx,
		`select c.current_segment_version_id, coalesce(s.channels, '{}') from campaigns c
		 left join segment_versions s on s.id = c.current_segment_version_id where c.id = $1`, id).Scan(&version, &channels)
	switch {
	case err != nil:
		return 0, fmt.Errorf("read the rule of campaign %d: %w", id, err)
	case version == nil:
		return 0, invalid("the campaign has no audience yet: a text is written for an audience")
	case !slices.Contains(channels, channel):
		return 0, invalid("the campaign does not go out by %s", channel)
	}
	return *version, nil
}

// writeContent adds a version of a text and makes it the current one.
func writeContent(ctx context.Context, tx pgx.Tx, id, segmentVersion int64, text content.Text, names []string) (version int64, err error) {
	var subjectOrNone *string
	if text.Channel == broker.Email {
		subjectOrNone = &text.Subject
	}
	var parts *int
	if text.Channel == broker.SMS {
		most := content.MostParts(text, names)
		parts = &most
	}
	err = tx.QueryRow(ctx,
		`insert into content_versions (campaign_id, segment_version_id, channel, status, subject, body, origin, parts)
		 values ($1, $2, $3, 'ready', $4, $5, 'human', $6) returning id`,
		id, segmentVersion, text.Channel, subjectOrNone, text.Body, parts).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("write the %s text of campaign %d: %w", text.Channel, id, err)
	}
	if _, err := tx.Exec(ctx, "update campaigns set "+column(text.Channel)+" = $2 where id = $1", id, version); err != nil {
		return 0, fmt.Errorf("make the %s text the current one of campaign %d: %w", text.Channel, id, err)
	}
	return version, nil
}
