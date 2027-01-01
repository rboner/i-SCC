package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/delivery"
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
		o, err := newestReview(ctx, tx, id)
		switch {
		case err != nil:
			return err
		case o.id != review || !now.Before(o.expires):
			return ErrReviewOver
		}
		if err := o.decode(); err != nil {
			return fmt.Errorf("the review of campaign %d cannot be read: %w", id, err)
		}
		if len(o.toAccept) > 0 && !accepted {
			return ErrNotAccepted
		}
		p, err := stillAsShown(ctx, tx, c, o)
		if err != nil {
			return err
		}
		for _, channel := range p.reading.Channels {
			approval.Channels[channel] = p.counts[channel]
		}
		if err := o.acknowledge(ctx, tx, p, now); err != nil {
			return fmt.Errorf("write the approval of campaign %d: %w", id, err)
		}
		return delivery.Enqueue(ctx, tx, id, p.recipients, now)
	})
	return approval, err
}

// opened is a review as it was kept: what it showed, and of which versions.
type opened struct {
	id            int64
	asOf, expires time.Time
	fingerprint   string
	versions      campaignRow
	everyone      bool
	// As they are stored, and after decode.
	storedRecipients, storedItems []byte
	recipients                    []who
	toAccept                      []Item
}

func newestReview(ctx context.Context, tx pgx.Tx, campaign int64) (opened, error) {
	var o opened
	err := tx.QueryRow(ctx,
		`select id, as_of, expires_at, fingerprint, recipients, to_accept, segment_version_id, sms_content_version_id, email_content_version_id, everyone
		 from reviews where campaign_id = $1 order by id desc limit 1`, campaign).
		Scan(&o.id, &o.asOf, &o.expires, &o.fingerprint, &o.storedRecipients, &o.storedItems, &o.versions.segment, &o.versions.sms, &o.versions.email, &o.everyone)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return o, ErrReviewOver
	case err != nil:
		return o, fmt.Errorf("read the review of campaign %d: %w", campaign, err)
	}
	return o, nil
}

func (o *opened) decode() error {
	return errors.Join(json.Unmarshal(o.storedRecipients, &o.recipients), json.Unmarshal(o.storedItems, &o.toAccept))
}

// stillAsShown works out again what the campaign would send. When that is not
// what the review showed, the error is Changed and says what is different.
func stillAsShown(ctx context.Context, tx pgx.Tx, c campaignRow, o opened) (prepared, error) {
	p, err := prepare(ctx, tx, c, o.asOf)
	edited := !sameVersion(c.segment, o.versions.segment) || o.versions.sms != nil && !sameVersion(c.sms, o.versions.sms) || o.versions.email != nil && !sameVersion(c.email, o.versions.email)
	if err != nil && !p.complete {
		var wrong *Invalid
		if edited && errors.As(err, &wrong) {
			return p, &Changed{Edited: true, Left: []Person{}, Joined: []Person{}}
		}
		return p, err
	}
	// Nobody is left, or a text has become too long for somebody. That is
	// a difference like any other one, and is told like one.
	if err != nil || p.fingerprint(c) != o.fingerprint || p.everyone != o.everyone {
		return p, changed(ctx, tx, o.recipients, p.who(), edited, p.everyone != o.everyone)
	}
	return p, nil
}

// acknowledge writes down what was accepted with the approval.
func (o opened) acknowledge(ctx context.Context, tx pgx.Tx, p prepared, now time.Time) error {
	accepted := o.toAccept
	if p.everyone {
		accepted = append([]Item{{Kind: "everyone", Text: "Kampanya bütün müşterilere gider."}}, accepted...)
	}
	encoded, err := json.Marshal(accepted)
	if err != nil {
		return fmt.Errorf("encode what was accepted: %w", err)
	}
	_, err = tx.Exec(ctx, "update reviews set approved_at = $2, acknowledgements = $3 where id = $1", o.id, now, encoded)
	return err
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

// Changed says that what would be sent now is not what the review showed.
// Nothing is sent then.
type Changed struct {
	// Left are the messages that were in the review and would not go out
	// now, and Joined those that would and were not, each by who gets it: a
	// customer with two channels can be there twice. Each list has the first
	// twenty, and the number says how many there are.
	Left, Joined           []Person
	LeftCount, JoinedCount int
	// Texts is how many people would get another text, on one channel or both.
	Texts int
	// Edited says that somebody changed the audience, the offer or a text.
	Edited bool
	// Everyone says that the audience is every customer now and was not, or
	// was and is not any more.
	Everyone bool
}

func (e *Changed) Error() string {
	return fmt.Sprintf("the campaign is not what the review showed: %d messages less, %d more, another text for %d people", e.LeftCount, e.JoinedCount, e.Texts)
}

// Person is somebody who gets a message, as a marketer sees them.
type Person struct {
	Customer int64  `json:"customer"`
	Name     string `json:"name"`
	Channel  string `json:"channel"`
}

// namesInAnError is how many messages an error names, by who gets them.
const namesInAnError = 20

// changed says how two lists of recipients differ.
func changed(ctx context.Context, tx pgx.Tx, before, now []who, edited, everyone bool) error {
	out := &Changed{Edited: edited, Everyone: everyone}
	key := func(w who) string { return fmt.Sprintf("%s %d %s", w.Channel, w.Customer, w.Address) }
	was, is := map[string]who{}, map[string]who{}
	texts := map[int64]bool{}
	for _, w := range before {
		was[key(w)] = w
	}
	for _, w := range now {
		is[key(w)] = w
		if old, there := was[key(w)]; there && old.Text != w.Text {
			texts[w.Customer] = true
		}
	}
	out.Texts = len(texts)
	missing := func(from []who, in map[string]who) (some []Person, n int, err error) {
		some = []Person{}
		for _, w := range from {
			if _, there := in[key(w)]; there {
				continue
			}
			if n++; n > namesInAnError {
				continue
			}
			p := Person{Customer: w.Customer, Channel: w.Channel}
			// A customer who is not there any more has left without a name.
			if err := tx.QueryRow(ctx, "select concat_ws(' ', first_name, last_name) from customers where id = $1", w.Customer).Scan(&p.Name); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, 0, fmt.Errorf("read the name of customer %d: %w", w.Customer, err)
			}
			some = append(some, p)
		}
		return some, n, nil
	}
	var err error
	if out.Left, out.LeftCount, err = missing(before, is); err != nil {
		return err
	}
	if out.Joined, out.JoinedCount, err = missing(now, was); err != nil {
		return err
	}
	return out
}

// NewerFailed is the kind of an item about a channel whose text was asked for
// anew and did not come out right, so that the one before it is sent.
const NewerFailed = "newer_text_failed"
