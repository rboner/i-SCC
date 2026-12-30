package campaign

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/content"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/segment"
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

// NewerFailed is the kind of an item about a channel whose text was asked for
// anew and did not come out right, so that the one before it is sent.
const NewerFailed = "newer_text_failed"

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
		var writing bool
		if err := tx.QueryRow(ctx,
			`select exists (select 1 from content_versions t join segment_versions s on s.id = $2
			                where t.campaign_id = $1 and t.channel = any(s.channels) and t.status = 'generating' and t.created_at > $3)`,
			id, c.segment, now.Add(-Abandoned)).Scan(&writing); err != nil {
			return fmt.Errorf("look for a text of campaign %d that is being written: %w", id, err)
		}
		if writing {
			return ErrWriting
		}
		p, err := prepare(ctx, tx, c, r.AsOf)
		if err != nil {
			return err
		}
		if p.everyone && !everyone {
			return ErrEveryone
		}
		r.Audience, r.ToAccept, r.Channels, r.Customers = view(p.reading, r.AsOf), p.items, map[string]ChannelReview{}, p.customers
		counts := map[string]Counts{}
		for _, channel := range p.reading.Channels {
			counts[channel] = p.counts[channel]
			r.Channels[channel] = p.show(channel)
		}
		recipients, err := json.Marshal(p.who())
		if err != nil {
			return fmt.Errorf("encode the recipients: %w", err)
		}
		numbers, err := json.Marshal(counts)
		if err != nil {
			return fmt.Errorf("encode the counts: %w", err)
		}
		items, err := json.Marshal(p.items)
		if err != nil {
			return fmt.Errorf("encode what is to be accepted: %w", err)
		}
		err = tx.QueryRow(ctx,
			`insert into reviews (campaign_id, segment_version_id, sms_content_version_id, email_content_version_id, as_of, fingerprint, recipients, counts, to_accept, expires_at, everyone, created_at)
			 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $5) returning id`,
			id, c.segment, c.used(p, broker.SMS), c.used(p, broker.Email), r.AsOf, p.fingerprint(c), recipients, numbers, items, r.ExpiresAt, p.everyone).Scan(&r.ID)
		if err != nil {
			return fmt.Errorf("write the review of campaign %d: %w", id, err)
		}
		return nil
	})
	return r, err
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
			// In a question of its own, now that the campaign is locked: the
			// one that waited for the lock still sees the reviews as they were
			// before the approval it waited for. A campaign from before there
			// were reviews has none.
			var approved int64
			err := tx.QueryRow(ctx, "select id from reviews where campaign_id = $1 and approved_at is not null", id).Scan(&approved)
			switch {
			case err != nil && !errors.Is(err, pgx.ErrNoRows):
				return fmt.Errorf("read which review of campaign %d was approved: %w", id, err)
			case err == nil && approved != review:
				return ErrApprovedOther
			}
			approval.Already = true
			return written(ctx, tx, id, approval.Channels)
		}

		var newest int64
		var asOf, expires time.Time
		var fingerprint string
		var shown, items []byte
		var versions campaignRow
		var wasEveryone bool
		err = tx.QueryRow(ctx,
			`select id, as_of, expires_at, fingerprint, recipients, to_accept, segment_version_id, sms_content_version_id, email_content_version_id, everyone
			 from reviews where campaign_id = $1 order by id desc limit 1`, id).
			Scan(&newest, &asOf, &expires, &fingerprint, &shown, &items, &versions.segment, &versions.sms, &versions.email, &wasEveryone)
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
		if err != nil || p.fingerprint(c) != fingerprint || p.everyone != wasEveryone {
			return changed(ctx, tx, before, p.who(), Changed{Edited: edited, Everyone: p.everyone != wasEveryone, EveryoneNow: p.everyone})
		}

		for _, channel := range p.reading.Channels {
			approval.Channels[channel] = p.counts[channel]
		}
		if p.everyone {
			said := "Kampanya bütün müşterilere gider."
			if p.matched < p.customers {
				said = fmt.Sprintf("Kampanya neredeyse herkese gider: %d müşteriden %d müşteri.", p.customers, p.matched)
			}
			toAccept = append([]Item{{Kind: "everyone", Text: said}}, toAccept...)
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
	if c.segment == nil {
		return p, invalid("the campaign has no audience yet")
	}
	reading, version, err := currentReading(ctx, tx, c.id, c.brief)
	if err != nil {
		return p, err
	}
	p.reading = reading
	if version == 0 {
		return p, invalid("the audience was written for another brief")
	}
	// A phrase that nobody decided about stops the campaign, also when the
	// rest of the brief makes a rule: it would go to people the brief did
	// not mean.
	if open := audience.Open(reading.Phrases, reading.Segment); len(open) > 0 {
		waiting := &Invalid{}
		for _, o := range open {
			waiting.Problems = append(waiting.Problems, fmt.Sprintf("the phrase %q of the brief waits for a decision", o.Text))
		}
		return p, waiting
	}
	if reading.Segment.Scope == segment.Filtered && reading.Segment.Rule == nil {
		return p, invalid("the campaign has no audience yet")
	}
	// Checked again: what runs is never a rule that only the past accepted.
	people, problems := segment.Check(reading.Segment)
	if len(problems) > 0 {
		return p, invalid("the rule of the campaign is no longer one the rule language accepts: %s", problems[0])
	}
	for _, w := range reading.Warnings {
		p.items = append(p.items, Item{Kind: w.Kind, Value: w.Value, Text: w.Text})
	}

	// In the order of the channels, so that a campaign without its texts is
	// told the same thing every time.
	texts := map[string]content.Text{}
	for _, channel := range reading.Channels {
		version := c.text(channel)
		if version == nil {
			return p, invalid("the campaign has no %s text yet", channel)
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
		if err != nil {
			return p, fmt.Errorf("read the %s text of campaign %d: %w", channel, c.id, err)
		}
		if !forThisRule {
			p.items = append(p.items, Item{Kind: StaleText, Channel: channel, Text: channelName(channel) + " metni başka bir kitle ya da teklif için yazıldı."})
		}
		var failed bool
		if err := tx.QueryRow(ctx,
			// One that was never closed has failed too, once its time is over.
			`select exists (select 1 from content_versions where campaign_id = $1 and channel = $2 and id > $3
			                and (status = 'failed' or status = 'generating' and created_at <= $4))`, c.id, channel, *version, asOf.Add(-Abandoned)).Scan(&failed); err != nil {
			return p, fmt.Errorf("look for a newer %s text of campaign %d: %w", channel, c.id, err)
		}
		if failed {
			p.items = append(p.items, Item{Kind: NewerFailed, Channel: channel, Text: channelName(channel) + " için istenen yeni metin kullanılamadı, bir önceki metin gönderilir."})
		}
		for _, w := range content.Compare(t, reading.Offer) {
			p.items = append(p.items, Item{Kind: w.Code, Channel: channel, Value: w.Value, Text: channelName(channel) + ": " + w.Text})
		}
		texts[channel] = t
	}

	ids, err := segment.Audience(ctx, tx, people, asOf)
	if err != nil {
		return p, fmt.Errorf("work out the audience of campaign %d: %w", c.id, err)
	}
	if p.customers, err = customers(ctx, tx); err != nil {
		return p, err
	}
	p.matched = len(ids)
	p.everyone = nearlyEveryone(reading.Segment.Scope, p.matched, p.customers)
	var unfit error
	for _, channel := range reading.Channels {
		counts, chosen, err := reach(ctx, tx, channel, ids)
		if err != nil {
			return p, fmt.Errorf("work out who of campaign %d can be reached by %s: %w", c.id, channel, err)
		}
		p.counts[channel] = counts
		// Once more, for the people of this moment: somebody with a longer
		// name may have come to the audience since the text was written.
		// The people are gathered all the same: an approval says who has
		// changed, and not only that a text does not fit any more.
		if err := asInvalid(content.Check(texts[channel], greetings(chosen))); err != nil && unfit == nil {
			unfit = err
		}
		for _, one := range chosen {
			subject, body := content.Render(texts[channel], one.name)
			p.recipients = append(p.recipients, delivery.Recipient{CustomerID: one.customer, Channel: channel, Address: one.address, Subject: subject, Body: body})
			p.names = append(p.names, one.name)
		}
	}
	p.complete = true
	if len(p.recipients) == 0 {
		return p, ErrEmpty
	}
	return p, unfit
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
