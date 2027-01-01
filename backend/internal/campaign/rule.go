package campaign

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// SchemaVersion is the version of the form in which a rule is stored: the
// whole segment, its scope and its rule, as the rule language writes it.
const SchemaVersion = "1"

// SetSegment gives a draft the rule of its audience and the channels it goes
// out on, as a new version, and returns the id of that version and the rule
// in words. A rule that the rule language does not accept is Invalid.
//
// What the model made of the brief goes along: the phrases with what was
// decided about them, the offer, and the warnings that are still true. A
// phrase whose condition is gone waits for a decision again. offer is nil
// when it stays as it is.
//
// A text belongs to the audience it was written for: when the rule or the
// offer is another one than before, the texts are no longer the campaign's.
// When only the channels change, they stay.
func SetSegment(ctx context.Context, db DB, id int64, s segment.Segment, channels []string, offer *audience.Offer, now time.Time) (version int64, sentence string, err error) {
	checked, problems := segment.Check(s)
	if len(problems) > 0 {
		return 0, "", refused(problems)
	}
	channels, err = knownChannels(channels)
	if err != nil {
		return 0, "", err
	}
	err = within(ctx, db, func(tx pgx.Tx) error {
		brief, err := draft(ctx, tx, id)
		if err != nil {
			return err
		}
		r, _, err := currentReading(ctx, tx, id, brief)
		if err != nil {
			return err
		}
		before := r.Segment
		checked = audience.Edited(before, checked, r.Phrases)
		r.Segment, r.Channels = checked, channels
		if offer != nil {
			r.Offer = *offer
		}
		r.Warnings = audience.Carry(r.Warnings, before, checked, r.Offer)
		version, err = writeVersion(ctx, tx, id, hashOf(brief), r, nil, true)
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
