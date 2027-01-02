package campaign

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/content"
)

// ReviewLasts is how long a review can be approved.
const ReviewLasts = 30 * time.Minute

var (
	// ErrReviewOver: what is to be approved is not the campaign's newest
	// review, or its time is over. It has to be opened again.
	ErrReviewOver = errors.New("this review is not the current one of the campaign, or its time is over; open a new one")
	// ErrNotAccepted: the review lists what the marketer has to have seen,
	// and the approval does not say that they accept it.
	ErrNotAccepted = errors.New("the review has points to accept, and the approval does not accept them")
)

// Item is one thing that the marketer has to have seen.
type Item struct {
	Kind    string `json:"kind"`
	Channel string `json:"channel,omitempty"`
	Value   string `json:"value,omitempty"`
	// Text says it in Turkish.
	Text string `json:"text"`
}

// StaleText is the kind of an item about a text that was written for another
// rule or another offer. The other kinds are those of the warnings of the
// audience and of the content.
const StaleText = "stale_text"

// Sample is one message as its customer would get it.
type Sample struct {
	Name    string `json:"name"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
	// Letters is the length that the limit is about: of the whole SMS, or
	// of the subject of an e-mail.
	Letters int `json:"letters"`
	// Parts is how many messages an SMS is charged as.
	Parts int `json:"parts,omitempty"`
}

// ChannelReview is what goes out on one channel.
type ChannelReview struct {
	Counts Counts `json:"counts"`
	// Typical is a message of middle length, and Longest the longest one.
	Typical *Sample `json:"typical"`
	Longest *Sample `json:"longest"`
	// MostParts is the highest number of messages that an SMS to anybody here
	// is charged as. It need not be the longest: one ş makes 71 letters two.
	MostParts int `json:"most_parts,omitempty"`
}

// Review is a campaign as it is to be approved: who gets which message, at
// one moment.
type Review struct {
	ID        int64     `json:"id"`
	AsOf      time.Time `json:"as_of"`
	ExpiresAt time.Time `json:"expires_at"`
	// Customers is how many there are, next to those who match.
	Customers int `json:"customers"`
	// Audience has the rule with the dates of that moment, and the phrases
	// of the brief with what became of each.
	Audience View                     `json:"audience"`
	Channels map[string]ChannelReview `json:"channels"`
	// ToAccept has to be accepted as a whole before the approval.
	ToAccept []Item `json:"to_accept"`
}

// OpenReview works out what the campaign would send at this moment, and keeps
// it for ReviewLasts. It does not begin while a text is being written: what
// it would show is about to be another one. everyone has to be set when the
// audience is every customer or nearly: no sentence of a brief stands in for
// that word. version is the audience that the word was given for, and a
// campaign that has another one by now gets no review; 0 asks for none.
func OpenReview(ctx context.Context, db DB, id, version int64, everyone bool, now time.Time) (Review, error) {
	// PostgreSQL keeps a moment to the microsecond, and the approval works
	// with the moment that it reads back.
	r := Review{AsOf: now.Truncate(time.Microsecond), ExpiresAt: now.Add(ReviewLasts).Truncate(time.Microsecond)}
	err := within(ctx, db, func(tx pgx.Tx) error {
		c, err := locked(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.status != "draft" {
			return ErrApproved
		}
		if version != 0 && (c.segment == nil || *c.segment != version) {
			return ErrMoved
		}
		if err := noTextOnItsWay(ctx, tx, c, now); err != nil {
			return err
		}
		p, err := prepare(ctx, tx, c, r.AsOf)
		if err != nil {
			return err
		}
		if p.everyone && !everyone {
			return ErrEveryone
		}
		r.Audience, r.ToAccept, r.Channels, r.Customers = view(p.reading, r.AsOf), p.items, map[string]ChannelReview{}, p.customers
		for _, channel := range p.reading.Channels {
			r.Channels[channel] = p.show(channel)
		}
		return r.keep(ctx, tx, c, p)
	})
	return r, err
}

// noTextOnItsWay fails with ErrWriting while a text for a channel of the
// campaign is being written.
func noTextOnItsWay(ctx context.Context, tx pgx.Tx, c campaignRow, now time.Time) error {
	var writing bool
	if err := tx.QueryRow(ctx,
		`select exists (select 1 from content_versions t join segment_versions s on s.id = $2
		                where t.campaign_id = $1 and t.channel = any(s.channels) and t.status = 'generating' and t.created_at > $3)`,
		c.id, c.segment, now.Add(-Abandoned)).Scan(&writing); err != nil {
		return fmt.Errorf("look for a text of campaign %d that is being written: %w", c.id, err)
	}
	if writing {
		return ErrWriting
	}
	return nil
}

// keep writes the review down, for the approval to compare with.
func (r *Review) keep(ctx context.Context, tx pgx.Tx, c campaignRow, p prepared) error {
	counts := map[string]Counts{}
	for _, channel := range p.reading.Channels {
		counts[channel] = p.counts[channel]
	}
	recipients, err := json.Marshal(p.who())
	if err != nil {
		return fmt.Errorf("encode the recipients: %w", err)
	}
	numbers, err := json.Marshal(counts)
	if err != nil {
		return fmt.Errorf("encode the counts: %w", err)
	}
	kept := p.items
	if p.everyone {
		// With the numbers that are shown now. The approval writes down these.
		kept = append([]Item{p.toEveryone()}, kept...)
	}
	items, err := json.Marshal(kept)
	if err != nil {
		return fmt.Errorf("encode what is to be accepted: %w", err)
	}
	err = tx.QueryRow(ctx,
		`insert into reviews (campaign_id, segment_version_id, sms_content_version_id, email_content_version_id, as_of, fingerprint, recipients, counts, to_accept, expires_at, everyone, created_at)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $5) returning id`,
		c.id, c.segment, c.used(p, broker.SMS), c.used(p, broker.Email), r.AsOf, p.fingerprint(c), recipients, numbers, items, r.ExpiresAt, p.everyone).Scan(&r.ID)
	if err != nil {
		return fmt.Errorf("write the review of campaign %d: %w", c.id, err)
	}
	return nil
}

// show returns what a review shows of a channel.
func (p prepared) show(channel string) ChannelReview {
	out := ChannelReview{Counts: p.counts[channel]}
	var all []Sample
	for i, r := range p.recipients {
		if r.Channel != channel {
			continue
		}
		s := Sample{Name: p.names[i], Subject: r.Subject, Body: r.Body, Letters: utf8.RuneCountInString(r.Subject)}
		if channel == broker.SMS {
			s.Letters, s.Parts = utf8.RuneCountInString(r.Body), content.Parts(r.Body)
			out.MostParts = max(out.MostParts, s.Parts)
		}
		all = append(all, s)
	}
	if len(all) == 0 {
		return out
	}
	// The subject of an e-mail is often the same for everybody, and then the
	// text under it says which one is the longest.
	slices.SortStableFunc(all, func(a, b Sample) int {
		return cmp.Or(a.Letters-b.Letters, utf8.RuneCountInString(a.Body)-utf8.RuneCountInString(b.Body))
	})
	out.Typical, out.Longest = &all[len(all)/2], &all[len(all)-1]
	return out
}
