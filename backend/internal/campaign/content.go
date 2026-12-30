package campaign

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// FirstName is the one variable a text may hold.
const FirstName = "{{first_name}}"

// SetContent gives a draft its text for one channel, as a new version that
// belongs to the current rule. An e-mail has a subject, an SMS has none.
//
// Only what the sending path cannot do without is checked here. The rules of
// a text, its length and what it may hold, are not written yet.
func SetContent(ctx context.Context, db DB, id int64, channel, subject, body string) (version int64, err error) {
	subject, body = strings.TrimSpace(subject), strings.TrimSpace(body)
	if err := checkContent(channel, subject, body); err != nil {
		return 0, err
	}
	err = within(ctx, db, func(tx pgx.Tx) error {
		if _, err := draft(ctx, tx, id); err != nil {
			return err
		}
		segmentVersion, err := versionFor(ctx, tx, id, channel)
		if err != nil {
			return err
		}
		version, err = writeContent(ctx, tx, id, segmentVersion, channel, subject, body)
		return err
	})
	return version, err
}

func checkContent(channel, subject, body string) error {
	switch {
	case channel != broker.SMS && channel != broker.Email:
		return invalid("%q is not a channel", channel)
	case body == "":
		return invalid("the text is empty")
	case channel == broker.SMS && subject != "":
		return invalid("an SMS has no subject")
	case channel == broker.Email && subject == "":
		return invalid("an e-mail needs a subject")
	case !storable(subject) || !storable(body):
		return invalid("the text holds a character that cannot be stored")
	}
	return nil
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
func writeContent(ctx context.Context, tx pgx.Tx, id, segmentVersion int64, channel, subject, body string) (version int64, err error) {
	var subjectOrNone *string
	if channel == broker.Email {
		subjectOrNone = &subject
	}
	err = tx.QueryRow(ctx,
		`insert into content_versions (campaign_id, segment_version_id, channel, status, subject, body, origin)
		 values ($1, $2, $3, 'ready', $4, $5, 'human') returning id`,
		id, segmentVersion, channel, subjectOrNone, body).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("write the %s text of campaign %d: %w", channel, id, err)
	}
	// The name of the column is one of two fixed words, never a value of the caller.
	column := map[string]string{broker.SMS: "current_sms_content_version_id", broker.Email: "current_email_content_version_id"}[channel]
	if _, err := tx.Exec(ctx, "update campaigns set "+column+" = $2 where id = $1", id, version); err != nil {
		return 0, fmt.Errorf("make the %s text the current one of campaign %d: %w", channel, id, err)
	}
	return version, nil
}
