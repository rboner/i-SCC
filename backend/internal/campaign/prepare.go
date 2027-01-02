package campaign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/content"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// campaignRow is a campaign with its current versions, locked.
type campaignRow struct {
	id                  int64
	brief, status       string
	segment, sms, email *int64
}

func locked(ctx context.Context, tx pgx.Tx, id int64) (campaignRow, error) {
	c := campaignRow{id: id}
	err := tx.QueryRow(ctx,
		`select brief, status, current_segment_version_id, current_sms_content_version_id, current_email_content_version_id
		 from campaigns where id = $1 for update`, id).Scan(&c.brief, &c.status, &c.segment, &c.sms, &c.email)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return c, ErrNotFound
	case err != nil:
		return c, fmt.Errorf("read campaign %d: %w", id, err)
	}
	return c, nil
}

// text is the current version of the text of a channel.
func (c campaignRow) text(channel string) *int64 {
	if channel == broker.Email {
		return c.email
	}
	return c.sms
}

// used is text for a channel that the campaign goes out by, and nil for one
// that is switched off: its text is no part of what is approved.
func (c campaignRow) used(p prepared, channel string) *int64 {
	if !slices.Contains(p.reading.Channels, channel) {
		return nil
	}
	return c.text(channel)
}

func sameVersion(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// prepared is everything that a campaign would send.
type prepared struct {
	reading    audience.Reading
	items      []Item
	counts     map[string]Counts
	recipients []delivery.Recipient
	names      []string // of the recipients, to greet with
	// everyone is set when the audience is every customer there is, or
	// nearly: by its scope, or by a rule that leaves hardly anybody out.
	everyone bool
	// matched is how many customers the rule selects, of all customers.
	matched, customers int
	// complete is set when the recipients are all there. An error next to it
	// is about them: there is nobody, or a text does not fit one of them.
	complete bool
}

// prepare works out what a campaign would send, with what its customers had
// done until asOf. It is the gate as well: a campaign that is not ready is an
// error that says why.
func prepare(ctx context.Context, tx pgx.Tx, c campaignRow, asOf time.Time) (prepared, error) {
	p := prepared{counts: map[string]Counts{}, items: []Item{}}
	people, err := p.readAudience(ctx, tx, c)
	if err != nil {
		return p, err
	}
	texts, err := p.readTexts(ctx, tx, c, asOf)
	if err != nil {
		return p, err
	}
	ids, err := segment.Audience(ctx, tx, people, asOf)
	if err != nil {
		return p, fmt.Errorf("work out the audience of campaign %d: %w", c.id, err)
	}
	if p.customers, err = customers(ctx, tx); err != nil {
		return p, err
	}
	p.matched = len(ids)
	p.everyone = nearlyEveryone(p.reading.Segment.Scope, p.matched, p.customers)
	unfit, err := p.address(ctx, tx, c, ids, texts)
	if err != nil {
		return p, err
	}
	p.complete = true
	if len(p.recipients) == 0 {
		return p, ErrEmpty
	}
	return p, unfit
}

// readAudience reads whom the campaign is for. The warnings of the reading have
// to be accepted.
func (p *prepared) readAudience(ctx context.Context, tx pgx.Tx, c campaignRow) (people segment.Segment, err error) {
	if c.segment == nil {
		return people, invalid("the campaign has no audience yet")
	}
	reading, version, err := currentReading(ctx, tx, c.id, c.brief)
	if err != nil {
		return people, err
	}
	p.reading = reading
	if version == 0 {
		return people, invalid("the audience was written for another brief")
	}
	// A phrase that nobody decided about stops the campaign, also when the
	// rest of the brief makes a rule: it would go to people the brief did
	// not mean.
	if open := audience.Open(reading.Phrases, reading.Segment); len(open) > 0 {
		waiting := &Invalid{}
		for _, o := range open {
			waiting.Problems = append(waiting.Problems, fmt.Sprintf("the phrase %q of the brief waits for a decision", o.Text))
		}
		return people, waiting
	}
	if reading.Segment.Scope == segment.Filtered && reading.Segment.Rule == nil {
		return people, invalid("the campaign has no audience yet")
	}
	// Checked again: what runs is never a rule that only the past accepted.
	people, problems := segment.Check(reading.Segment)
	if len(problems) > 0 {
		return people, invalid("the rule of the campaign is no longer one the rule language accepts: %s", problems[0])
	}
	for _, w := range reading.Warnings {
		p.items = append(p.items, Item{Kind: w.Kind, Value: w.Value, Text: w.Text})
	}
	return people, nil
}

// readTexts reads the text of each channel. What a person should have seen in
// one has to be accepted.
func (p *prepared) readTexts(ctx context.Context, tx pgx.Tx, c campaignRow, asOf time.Time) (map[string]content.Text, error) {
	// In the order of the channels, so that a campaign without its texts is
	// told the same thing every time.
	texts := map[string]content.Text{}
	for _, channel := range p.reading.Channels {
		version := c.text(channel)
		if version == nil {
			return nil, invalid("the campaign has no %s text yet", channel)
		}
		t := content.Text{Channel: channel}
		var forThisRule bool
		// A text is stale when the rule or the offer is another one than
		// it was written for. The channels are no part of that: a channel
		// can be switched off and on again.
		err := tx.QueryRow(ctx,
			`select coalesce(w.rule = cur.rule and w.offer = cur.offer, false), coalesce(t.subject, ''), coalesce(t.body, '')
			 from content_versions t join segment_versions w on w.id = t.segment_version_id
			 join segment_versions cur on cur.id = $2 where t.id = $1 and t.status = 'ready'`, *version, *c.segment).Scan(&forThisRule, &t.Subject, &t.Body)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, invalid("the %s text of the campaign is not finished", channel)
		}
		if err != nil {
			return nil, fmt.Errorf("read the %s text of campaign %d: %w", channel, c.id, err)
		}
		if !forThisRule {
			p.items = append(p.items, Item{Kind: StaleText, Channel: channel, Text: channelName(channel) + " metni başka bir kitle ya da teklif için yazıldı."})
		}
		failed, err := newerFailed(ctx, tx, c.id, channel, *version, asOf)
		if err != nil {
			return nil, err
		}
		if failed {
			p.items = append(p.items, Item{Kind: NewerFailed, Channel: channel, Text: channelName(channel) + " için istenen yeni metin kullanılamadı, bir önceki metin gönderilir."})
		}
		for _, w := range content.Compare(t, p.reading.Offer) {
			p.items = append(p.items, Item{Kind: w.Code, Channel: channel, Value: w.Value, Text: channelName(channel) + ": " + w.Text})
		}
		texts[channel] = t
	}
	return texts, nil
}

// newerFailed says whether a text that was asked for after this version could not
// be used.
func newerFailed(ctx context.Context, tx pgx.Tx, id int64, channel string, version int64, asOf time.Time) (failed bool, err error) {
	err = tx.QueryRow(ctx,
		// One that was never closed has failed too, once its time is over.
		`select exists (select 1 from content_versions where campaign_id = $1 and channel = $2 and id > $3
		                and (status = 'failed' or status = 'generating' and created_at <= $4))`, id, channel, version, asOf.Add(-Abandoned)).Scan(&failed)
	if err != nil {
		return false, fmt.Errorf("look for a newer %s text of campaign %d: %w", channel, id, err)
	}
	return failed, nil
}

// address gives everybody who can be reached their text. unfit says that a text
// does not fit somebody.
func (p *prepared) address(ctx context.Context, tx pgx.Tx, c campaignRow, ids []int64, texts map[string]content.Text) (unfit, err error) {
	for _, channel := range p.reading.Channels {
		counts, chosen, err := reach(ctx, tx, channel, ids)
		if err != nil {
			return nil, fmt.Errorf("work out who of campaign %d can be reached by %s: %w", c.id, channel, err)
		}
		p.counts[channel] = counts
		// Once more, for the people of this moment: somebody with a longer
		// name may have come to the audience since the text was written.
		// The people are gathered all the same: an approval says who has
		// changed, and not only that a text does not fit any more.
		// A text that nobody gets fits everybody: without names it would be
		// measured with the neutral one.
		if len(chosen) > 0 && unfit == nil {
			unfit = asInvalid(content.Check(texts[channel], greetings(chosen)))
		}
		for _, one := range chosen {
			subject, body := content.Render(texts[channel], one.name)
			p.recipients = append(p.recipients, delivery.Recipient{CustomerID: one.customer, Channel: channel, Address: one.address, Subject: subject, Body: body})
			p.names = append(p.names, one.name)
		}
	}
	return unfit, nil
}

func channelName(channel string) string {
	return map[string]string{broker.SMS: "SMS", broker.Email: "E-posta"}[channel]
}

// who is a recipient as a review keeps it: the text is a hash.
type who struct {
	Channel  string `json:"channel"`
	Customer int64  `json:"customer"`
	Address  string `json:"address"`
	Text     string `json:"text"`
}

// who returns the recipients in the order in which they are compared.
func (p prepared) who() []who {
	out := make([]who, len(p.recipients))
	for i, r := range p.recipients {
		sum := sha256.Sum256([]byte(r.Subject + "\x00" + r.Body))
		out[i] = who{r.Channel, r.CustomerID, r.Address, hex.EncodeToString(sum[:])}
	}
	slices.SortFunc(out, func(a, b who) int {
		return strings.Compare(a.Channel+"\x00"+a.Address, b.Channel+"\x00"+b.Address)
	})
	return out
}

// fingerprint is one value for all that the marketer sees: the versions of
// the audience and of the texts, and who gets which text.
func (p prepared) fingerprint(c campaignRow) string {
	h := sha256.New()
	number := func(v *int64) int64 {
		if v == nil {
			return 0
		}
		return *v
	}
	_, _ = fmt.Fprintf(h, "%d %d %d\n", number(c.segment), number(c.used(p, broker.SMS)), number(c.used(p, broker.Email)))
	for _, w := range p.who() {
		_, _ = fmt.Fprintf(h, "%s %d %q %s\n", w.Channel, w.Customer, w.Address, w.Text)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// customers counts all customers there are.
func customers(ctx context.Context, tx pgx.Tx) (n int, err error) {
	if err := tx.QueryRow(ctx, "select count(*) from customers").Scan(&n); err != nil {
		return 0, fmt.Errorf("count the customers: %w", err)
	}
	return n, nil
}

// nearlyEveryone says whether an audience is so large that somebody has to say
// that it is meant: every customer, or at least nine in ten. A rule can say
// "everybody" in many ways that do not look like it, "language is tr or en"
// for one, and "in Konya or not in Konya" leaves out only those without a
// city; a brief can talk a model into any of them. So the people are counted,
// and the rule is not asked. Those who match are counted and not those who
// can be reached: it is about what the rule means.
func nearlyEveryone(scope segment.Scope, matched, all int) bool {
	return scope == segment.Everyone || matched > 0 && 10*matched >= 9*all
}
