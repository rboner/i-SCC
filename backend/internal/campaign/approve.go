package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Approval is what an approval did.
type Approval struct {
	// Already says that the campaign had been approved before: a second
	// click changes nothing, and is told how many messages each channel of
	// the campaign has.
	Already  bool              `json:"already"`
	Channels map[string]Counts `json:"channels"`
}

// Approve sends a campaign as its review showed it. In one transaction it
// works out again who would get which text, for the moment of the review and
// with the consent and the addresses of now, and compares: when anything is
// different nothing is sent, and the error says what. Otherwise it writes a
// row and its first message for everybody and sets the campaign to sending.
// The relay carries the messages to the broker afterwards.
//
// What customers did after the review was opened is not looked at. Consent is
// read once more when a worker claims a row.
//
// A second approval changes nothing, and is told what the first one did.
func Approve(ctx context.Context, db DB, id, review int64, accepted bool, now time.Time) (Approval, error) {
	approval := Approval{Channels: map[string]Counts{}}
	err := within(ctx, db, func(tx pgx.Tx) error {
		c, err := locked(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.status != "draft" {
			approval.Already = true
			return written(ctx, tx, id, approval.Channels)
		}

		var newest int64
		var asOf, expires time.Time
		var fingerprint string
		var shown, items []byte
		var versions campaignRow
		err = tx.QueryRow(ctx,
			`select id, as_of, expires_at, fingerprint, recipients, to_accept, segment_version_id, sms_content_version_id, email_content_version_id
			 from reviews where campaign_id = $1 order by id desc limit 1`, id).
			Scan(&newest, &asOf, &expires, &fingerprint, &shown, &items, &versions.segment, &versions.sms, &versions.email)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrReviewOver
		case err != nil:
			return fmt.Errorf("read the review of campaign %d: %w", id, err)
		case newest != review || !now.Before(expires):
			return ErrReviewOver
		}
		var before []who
		var toAccept []Item
		if err := errors.Join(json.Unmarshal(shown, &before), json.Unmarshal(items, &toAccept)); err != nil {
			return fmt.Errorf("the review of campaign %d cannot be read: %w", id, err)
		}
		if len(toAccept) > 0 && !accepted {
			return ErrNotAccepted
		}

		p, err := prepare(ctx, tx, c, asOf)
		edited := !sameVersion(c.segment, versions.segment) || versions.sms != nil && !sameVersion(c.sms, versions.sms) || versions.email != nil && !sameVersion(c.email, versions.email)
		if err != nil && !p.complete {
			var wrong *Invalid
			if edited && errors.As(err, &wrong) {
				return &Changed{Edited: true, Left: []Person{}, Joined: []Person{}}
			}
			return err
		}
		// Nobody is left, or a text has become too long for somebody. That is
		// a difference like any other one, and is told like one.
		if err != nil || p.fingerprint(c) != fingerprint {
			return changed(ctx, tx, before, p.who(), edited)
		}

		for _, channel := range p.reading.Channels {
			approval.Channels[channel] = p.counts[channel]
		}
		if p.reading.Segment.Scope == segment.Everyone {
			toAccept = append([]Item{{Kind: "everyone", Text: "Kampanya bütün müşterilere gider."}}, toAccept...)
		}
		acknowledged, err := json.Marshal(toAccept)
		if err != nil {
			return fmt.Errorf("encode what was accepted: %w", err)
		}
		if _, err := tx.Exec(ctx, "update reviews set approved_at = $2, acknowledgements = $3 where id = $1", newest, now, acknowledged); err != nil {
			return fmt.Errorf("write the approval of campaign %d: %w", id, err)
		}
		return delivery.Enqueue(ctx, tx, id, p.recipients, now)
	})
	return approval, err
}

// written fills in, for a campaign that was approved before, how many rows
// each of its channels has: also for a channel that has none.
func written(ctx context.Context, tx pgx.Tx, id int64, channels map[string]Counts) error {
	rows, err := tx.Query(ctx,
		`select of.channel, (select count(*) from deliveries d where d.campaign_id = c.id and d.channel = of.channel)
		 from campaigns c join segment_versions s on s.id = c.current_segment_version_id, unnest(s.channels) as of(channel)
		 where c.id = $1`, id)
	if err != nil {
		return fmt.Errorf("count the rows of campaign %d: %w", id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var channel string
		var n int
		if err := rows.Scan(&channel, &n); err != nil {
			return fmt.Errorf("count the rows of campaign %d: %w", id, err)
		}
		channels[channel] = Counts{Sending: n, SendingOnly: true}
	}
	return rows.Err()
}
