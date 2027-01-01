package campaign

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/content"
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

// Approve sends a campaign: in one transaction it works out who gets which
// text, writes a row and its first message for each of them, and sets the
// campaign to sending. Either all of that happens or none of it; the relay
// carries the messages to the broker afterwards.
//
// Who is written to is decided at this moment: the rule is run as of now,
// and an address counts when it has consent now. Consent is read once more
// when a worker claims a row.
//
// everyone has to be set when the audience is every customer.
func Approve(ctx context.Context, db DB, id int64, everyone bool, now time.Time) (Approval, error) {
	approval := Approval{Channels: map[string]Counts{}}
	err := within(ctx, db, func(tx pgx.Tx) error {
		c, err := lockForApproval(ctx, tx, id)
		switch {
		case err != nil:
			return err
		case c.approved:
			approval.Already = true
			return written(ctx, tx, id, approval.Channels)
		case c.segmentVersion == nil:
			return invalid("the campaign has no audience yet")
		}
		people, channels, err := c.audience(ctx, tx)
		if err != nil {
			return err
		}
		if people.Scope == segment.Everyone && !everyone {
			return ErrEveryone
		}
		// In the order of the channels, so that a campaign without its texts
		// is told the same thing every time.
		texts := map[string]content.Text{}
		for _, channel := range channels {
			if texts[channel], err = c.text(ctx, tx, channel); err != nil {
				return err
			}
		}

		ids, err := segment.Audience(ctx, tx, people, now)
		if err != nil {
			return fmt.Errorf("work out the audience of campaign %d: %w", id, err)
		}
		var recipients []delivery.Recipient
		for _, channel := range channels {
			counts, chosen, err := reach(ctx, tx, channel, ids)
			if err != nil {
				return fmt.Errorf("work out who of campaign %d can be reached by %s: %w", id, channel, err)
			}
			approval.Channels[channel] = counts
			// Once more, for the people of this moment: somebody with a
			// longer name may have come to the audience since the text was
			// written. A text that nobody gets fits everybody: without names it
			// would be measured with the neutral one.
			if len(chosen) > 0 {
				if err := asInvalid(content.Check(texts[channel], greetings(chosen))); err != nil {
					return err
				}
			}
			for _, p := range chosen {
				subject, body := content.Render(texts[channel], p.name)
				recipients = append(recipients, delivery.Recipient{CustomerID: p.customer, Channel: channel, Address: p.address, Subject: subject, Body: body})
			}
		}
		if len(recipients) == 0 {
			return ErrEmpty
		}
		return delivery.Enqueue(ctx, tx, id, recipients, now)
	})
	return approval, err
}

// approvable is a campaign as an approval finds it, locked.
type approvable struct {
	id             int64
	brief          string
	approved       bool
	segmentVersion *int64
	content        map[string]*int64 // the current text of each channel
}

func lockForApproval(ctx context.Context, tx pgx.Tx, id int64) (approvable, error) {
	c := approvable{id: id}
	var status string
	var sms, email *int64
	err := tx.QueryRow(ctx,
		`select brief, status, current_segment_version_id, current_sms_content_version_id, current_email_content_version_id
		 from campaigns where id = $1 for update`, id).Scan(&c.brief, &status, &c.segmentVersion, &sms, &email)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, fmt.Errorf("read campaign %d: %w", id, err)
	}
	c.approved = status != "draft"
	c.content = map[string]*int64{broker.SMS: sms, broker.Email: email}
	return c, nil
}

// audience returns whom the campaign is for, and on which channels.
func (c approvable) audience(ctx context.Context, tx pgx.Tx) (people segment.Segment, channels []string, err error) {
	reading, version, err := currentReading(ctx, tx, c.id, c.brief)
	if err != nil {
		return people, nil, err
	}
	if version == 0 {
		return people, nil, invalid("the audience was written for another brief")
	}
	// A phrase that nobody decided about stops the campaign, also when
	// the rest of the brief makes a rule: it would go to people the
	// brief did not mean.
	if open := audience.Open(reading.Phrases, reading.Segment); len(open) > 0 {
		waiting := &Invalid{}
		for _, p := range open {
			waiting.Problems = append(waiting.Problems, fmt.Sprintf("the phrase %q of the brief waits for a decision", p.Text))
		}
		return people, nil, waiting
	}
	if reading.Segment.Scope == segment.Filtered && reading.Segment.Rule == nil {
		return people, nil, invalid("the campaign has no audience yet")
	}
	// Checked again: what runs is never a rule that only the past accepted.
	people, problems := segment.Check(reading.Segment)
	if len(problems) > 0 {
		return people, nil, invalid("the rule of the campaign is no longer one the rule language accepts: %s", problems[0])
	}
	return people, reading.Channels, nil
}

// text returns the current text of a channel. A text is stale when the rule is
// another one than the rule it was written for. The channels of the campaign
// are not part of that: a channel can be switched off and on again.
func (c approvable) text(ctx context.Context, tx pgx.Tx, channel string) (content.Text, error) {
	version := c.content[channel]
	if version == nil {
		return content.Text{}, invalid("the campaign has no %s text yet", channel)
	}
	t := content.Text{Channel: channel}
	var forThisRule bool
	var status string
	var subject *string
	err := tx.QueryRow(ctx,
		`select coalesce(w.rule = cur.rule and w.offer = cur.offer, false), t.status, t.subject, t.body
		 from content_versions t
		 join segment_versions w on w.id = t.segment_version_id
		 join segment_versions cur on cur.id = $2
		 where t.id = $1`, *version, *c.segmentVersion).
		Scan(&forThisRule, &status, &subject, &t.Body)
	if err != nil {
		return content.Text{}, fmt.Errorf("read the %s text of campaign %d: %w", channel, c.id, err)
	}
	if !forThisRule || status != "ready" {
		return content.Text{}, invalid("the %s text was not written for the current audience", channel)
	}
	if subject != nil {
		t.Subject = *subject
	}
	return t, nil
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
