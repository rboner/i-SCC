package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/delivery"
)

// Approval is what an approval did.
type Approval struct {
	// Already says that the campaign had been approved before, from this very
	// review: a second click changes nothing, and is told how many messages
	// each channel of the campaign has.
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
// A second approval of the same review changes nothing, and is told what the
// first one did. One of another review is told so: what went out is not what
// whoever asks has seen.
func Approve(ctx context.Context, db DB, id, review int64, accepted bool, now time.Time) (Approval, error) {
	approval := Approval{Channels: map[string]Counts{}}
	err := within(ctx, db, func(tx pgx.Tx) error {
		c, err := locked(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.status != "draft" {
			if err := sameReview(ctx, tx, id, review); err != nil {
				return err
			}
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

// sameReview fails with ErrApprovedOther when a campaign was approved with
// another review. It asks in a question of its own, now that the campaign is
// locked: the one that waited for the lock still sees the reviews as they were
// before the approval it waited for. A campaign from before there were reviews
// has none.
func sameReview(ctx context.Context, tx pgx.Tx, id, review int64) error {
	var approved int64
	err := tx.QueryRow(ctx, "select id from reviews where campaign_id = $1 and approved_at is not null", id).Scan(&approved)
	switch {
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("read which review of campaign %d was approved: %w", id, err)
	case err == nil && approved != review:
		return ErrApprovedOther
	}
	return nil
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
	// toEveryone is the sentence about everyone as the review showed it. A review
	// from before it was kept has none.
	toEveryone *Item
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
	if err := errors.Join(json.Unmarshal(o.storedRecipients, &o.recipients), json.Unmarshal(o.storedItems, &o.toAccept)); err != nil {
		return err
	}
	if len(o.toAccept) > 0 && o.toAccept[0].Kind == toEveryone {
		o.toEveryone, o.toAccept = &o.toAccept[0], o.toAccept[1:]
	}
	return nil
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
		return p, changed(ctx, tx, o.recipients, p.who(), Changed{Edited: edited, Everyone: p.everyone != o.everyone, EveryoneNow: p.everyone})
	}
	return p, nil
}

// toEveryone is the kind of the item that says that a campaign goes to everybody.
const toEveryone = "everyone"

// toEveryone says that a campaign goes to every customer, or to how many of them.
func (p prepared) toEveryone() Item {
	if p.matched < p.customers {
		return Item{Kind: toEveryone, Text: fmt.Sprintf("Kampanya neredeyse herkese gider: %d müşteriden %d müşteri.", p.customers, p.matched)}
	}
	return Item{Kind: toEveryone, Text: "Kampanya bütün müşterilere gider."}
}

// acknowledge writes down what was accepted with the approval.
func (o opened) acknowledge(ctx context.Context, tx pgx.Tx, p prepared, now time.Time) error {
	accepted := o.toAccept
	if p.everyone {
		said := p.toEveryone()
		if o.toEveryone != nil {
			said = *o.toEveryone
		}
		accepted = append([]Item{said}, accepted...)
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
	// Edited says that somebody saved the brief, the audience, the offer or a
	// text once more.
	Edited bool
	// Everyone says that the audience is every customer or nearly now and was
	// not, or was and is not any more. EveryoneNow says which of the two.
	Everyone, EveryoneNow bool
}

// Error says what there is to say, and leaves out what stayed the same.
func (e *Changed) Error() string {
	var what []string
	add := func(is bool, text string) {
		if is {
			what = append(what, text)
		}
	}
	add(e.Edited, "its brief, audience, offer or a text was saved again")
	add(e.Everyone && e.EveryoneNow, "the audience is every customer now, or nearly")
	add(e.Everyone && !e.EveryoneNow, "the audience is not nearly every customer any more")
	add(e.LeftCount > 0, fmt.Sprintf("%d messages less", e.LeftCount))
	add(e.JoinedCount > 0, fmt.Sprintf("%d messages more", e.JoinedCount))
	add(e.Texts > 0, fmt.Sprintf("another text for %d people", e.Texts))
	said := "the campaign is not what the review showed"
	if len(what) > 0 {
		said += ": " + strings.Join(what, ", ")
	}
	return said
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
func changed(ctx context.Context, tx pgx.Tx, before, now []who, known Changed) error {
	out := &known
	texts := map[int64]bool{}
	key := func(w who) string { return fmt.Sprintf("%s %d %s", w.Channel, w.Customer, w.Address) }
	was, is := map[string]who{}, map[string]who{}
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
