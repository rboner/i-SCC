package campaign_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/content"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/testdb"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

func kindsOf(items []campaign.Item) string {
	var out []string
	for _, i := range items {
		out = append(out, strings.TrimSpace(i.Channel+" "+i.Kind+" "+i.Value))
	}
	return strings.Join(out, ", ")
}

// What a marketer sees before they approve: the rule at one moment, how many
// people of each kind there are, two messages as their customers would get
// them, and nothing to accept. The approval does what was shown.
func TestAReviewShowsWhatIsSent(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	r := review(t, conn, id)
	if !r.AsOf.Equal(now) || !r.ExpiresAt.Equal(now.Add(30*time.Minute)) || !strings.Contains(r.Audience.Rule, here) || len(r.ToAccept) != 0 || r.ToAccept == nil {
		t.Errorf("the review: %+v", r)
	}
	sms, mail := r.Channels[broker.SMS], r.Channels[broker.Email]
	if sms.Counts != (campaign.Counts{Matched: 5, NoConsent: 1, Duplicate: 1, Sending: 3}) || mail.Counts != (campaign.Counts{Matched: 5, NoAddress: 1, NoConsent: 1, Sending: 3}) {
		t.Errorf("the counts: %+v, %+v", sms.Counts, mail.Counts)
	}
	neutral := "Merhaba " + content.Neutral + ", indirim başladı." + content.OptOut
	if sms.Longest == nil || sms.Longest.Body != neutral || sms.Longest.Letters != len([]rune(neutral)) || sms.Longest.Parts != content.Parts(neutral) || sms.Longest.Parts == 0 || sms.Longest.Name != "" || sms.Typical.Body != neutral {
		t.Errorf("the SMS: typical %+v, longest %+v", sms.Typical, sms.Longest)
	}
	if mail.Longest == nil || mail.Longest.Subject != content.Neutral+", size özel" || mail.Longest.Letters != len([]rune(content.Neutral+", size özel")) || mail.Longest.Parts != 0 {
		t.Errorf("the e-mail: %+v", mail.Longest)
	}
	approval, err := campaign.Approve(ctx, conn, id, r.ID, false, now.Add(29*time.Minute))
	if err != nil || approval.Channels[broker.SMS] != sms.Counts || approval.Channels[broker.Email] != mail.Counts {
		t.Fatalf("%+v, %v", approval, err)
	}
	if got := rows(t, conn, id, broker.SMS); len(got) != 3 || got[0].body != neutral {
		t.Errorf("the messages: %+v", got)
	}
	if n := count(t, conn, "select count(*) from reviews where approved_at = $1 and acknowledgements = '[]' and jsonb_array_length(recipients) = 6", now.Add(29*time.Minute)); n != 1 {
		t.Error("the review does not say that it was approved")
	}
	if n := count(t, conn, "select count(*) from reviews where recipients::text like '%indirim%'"); n != 0 {
		t.Error("the review holds the texts, and their hashes are enough")
	}
	if _, err := campaign.OpenReview(ctx, conn, id, 0, false, now); !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("a review of an approved campaign: %v", err)
	}
}

// What is sent is what was shown, or nothing. Between the review and the
// approval something changes, and the approval says what, by name.
func TestAnApprovalOfSomethingElse(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	do := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	text := func(id int64) {
		t.Helper()
		if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "başka bir metin", now); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		what         string
		change, undo func(id int64)
		left, joined []string
		texts        int
		edited       bool
	}{
		{what: "a consent is taken back", left: []string{"4 Deniz D sms"},
			change: func(int64) { do("update channel_consents set allowed = false where address = '905321110004'") },
			undo:   func(int64) { do("update channel_consents set allowed = true where address = '905321110004'") }},
		{what: "a consent is given", joined: []string{"5 Ece E sms"},
			change: func(int64) {
				do("update channel_consents set allowed = true where address = '905321110005' and channel = 'sms'")
			},
			undo: func(int64) {
				do("update channel_consents set allowed = false where address = '905321110005' and channel = 'sms'")
			}},
		// The number of messages is the same, and one goes to somebody else.
		{what: "one person for another", left: []string{"4 Deniz D sms"}, joined: []string{"5 Ece E sms"},
			change: func(int64) {
				do("update channel_consents set allowed = address = '905321110005' where address in ('905321110004', '905321110005') and channel = 'sms'")
			},
			undo: func(int64) {
				do("update channel_consents set allowed = address = '905321110004' where address in ('905321110004', '905321110005') and channel = 'sms'")
			}},
		{what: "a name", texts: 1,
			change: func(int64) { do("update customers set first_name = 'Derya' where id = 4") },
			undo:   func(int64) { do("update customers set first_name = 'Deniz' where id = 4") }},
		{what: "a phone number", left: []string{"4 Deniz D sms"}, joined: []string{"4 Deniz D sms"},
			change: func(int64) {
				do("insert into channel_consents (channel, address, allowed) values ('sms', '905321119999', true)")
				do("update customers set phone = '905321119999' where id = 4")
			},
			undo: func(int64) { do("update customers set phone = '905321110004' where id = 4") }},
		{what: "a text", change: text, texts: 3, edited: true},
		{what: "the offer", edited: true, change: func(id int64) {
			if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, &audience.Offer{Discount: "%50"}, now); err != nil {
				t.Fatal(err)
			}
		}},
		{what: "a channel is switched off", edited: true, left: []string{"1 Ayşe A email", "2 B email", "3 Can C email"}, change: func(id int64) {
			if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.SMS}, nil, now); err != nil {
				t.Fatal(err)
			}
		}},
		{what: "the brief", edited: true, change: func(id int64) {
			if err := campaign.SetBrief(ctx, conn, id, "another brief"); err != nil {
				t.Fatal(err)
			}
		}},
		{what: "a customer is deleted", left: []string{"4 sms"},
			change: func(int64) { do("delete from customers where id = 4") },
			undo: func(int64) {
				do("insert into customers (id, first_name, last_name, birth_date, language, loyalty_tier, city, phone) values (4, 'Deniz', 'D', '1990-01-01', 'tr', 'standard', $1, '905321110004')", here)
			}},
		{what: "everybody has taken their consent back", left: []string{"1 Ayşe A email", "2 B email", "3 Can C email", "1 Ayşe A sms", "2 B sms", "4 Deniz D sms"},
			change: func(int64) { do("update channel_consents set allowed = false") }},
	} {
		id := ready(t, conn)
		r := review(t, conn, id)
		c.change(id)
		_, err := campaign.Approve(ctx, conn, id, r.ID, true, now)
		var changed *campaign.Changed
		if !errors.As(err, &changed) {
			t.Errorf("%s: %v, want a difference", c.what, err)
			continue
		}
		say := func(people []campaign.Person) (out []string) {
			for _, p := range people {
				out = append(out, strings.Join(strings.Fields(strings.Join([]string{string(rune('0' + p.Customer)), p.Name, p.Channel}, " ")), " "))
			}
			return out
		}
		if left, joined := say(changed.Left), say(changed.Joined); !slices.Equal(left, c.left) || !slices.Equal(joined, c.joined) || changed.LeftCount != len(c.left) || changed.JoinedCount != len(c.joined) || changed.Texts != c.texts || changed.Edited != c.edited {
			t.Errorf("%s: %q left, %q joined, %d other texts, edited %v; want %q, %q, %d, %v", c.what, left, joined, changed.Texts, changed.Edited, c.left, c.joined, c.texts, c.edited)
		}
		if n := count(t, conn, "select (select count(*) from deliveries) + (select count(*) from outbox) + (select count(*) from reviews where approved_at is not null)"); n != 0 {
			t.Fatalf("%s: the approval was refused and wrote %d rows", c.what, n)
		}
		if c.undo != nil {
			c.undo(id)
			// As it was shown again: the same review can be approved.
			if _, err := campaign.Approve(ctx, conn, id, r.ID, true, now); err != nil {
				t.Errorf("%s, and back: %v", c.what, err)
			}
			do("delete from outbox")
			do("delete from deliveries")
			do("update reviews set approved_at = null")
		}
	}
}

// Nobody edited anything, and a text no longer fits: a name grew. That is a
// difference and says what differs. The next review says what is wrong.
func TestANameThatGrewIsADifference(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	tight := strings.Repeat("a", content.Budget(broker.SMS)-20) + content.FirstName
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", tight, now); err != nil {
		t.Fatal(err)
	}
	r := review(t, conn, id)
	if _, err := conn.Exec(ctx, "update customers set first_name = $1 where id = 4", strings.Repeat("Ü", 30)); err != nil {
		t.Fatal(err)
	}
	var changed *campaign.Changed
	if _, err := campaign.Approve(ctx, conn, id, r.ID, true, now); !errors.As(err, &changed) || changed.Texts != 1 || changed.LeftCount != 0 || changed.JoinedCount != 0 || changed.Edited {
		t.Errorf("want one other text and nothing else, got %+v: %v", changed, err)
	}
	if _, err := campaign.OpenReview(ctx, conn, id, 0, false, now); !strings.Contains(problem(err), "1 alıcıda") {
		t.Errorf("the next review: %v", err)
	}
}

// Everybody who would get the SMS has withdrawn, and its text fits no longer name
// than theirs, not even the neutral one. Nobody gets it, so it stops no review.
func TestAReviewWithATextThatNobodyGets(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	withdraw := func(where string) {
		t.Helper()
		if _, err := conn.Exec(ctx, "update channel_consents set allowed = false where "+where); err != nil {
			t.Fatal(err)
		}
	}
	withdraw("channel = 'sms' and address <> '905321110004'")
	tight := strings.Repeat("a", content.Budget(broker.SMS)-len("Deniz")) + content.FirstName
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", tight, now); err != nil {
		t.Fatal(err)
	}
	withdraw("channel = 'sms'")
	r, err := campaign.OpenReview(ctx, conn, id, 0, false, now)
	if err != nil {
		t.Fatalf("the review: %v", err)
	}
	approval, err := campaign.Approve(ctx, conn, id, r.ID, true, now)
	if err != nil || approval.Channels[broker.SMS].Sending != 0 || approval.Channels[broker.Email].Sending == 0 {
		t.Errorf("the approval: %+v, %v; want e-mails and no SMS", approval, err)
	}
}

// Many people have left. The error names twenty of them and counts all.
func TestADifferenceOfManyPeople(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	for _, sql := range []string{
		"insert into customers (id, first_name, last_name, birth_date, language, loyalty_tier, city, phone) select n, 'Ad', 'S', '1990-01-01', 'tr', 'standard', '" + here + "', '9053212' || n from generate_series(10001, 10025) n",
		"insert into channel_consents (channel, address, allowed) select 'sms', '9053212' || n, true from generate_series(10001, 10025) n",
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// Enough others elsewhere, so that these are not nearly everyone.
	if _, err := conn.Exec(ctx, "insert into customers (id, last_name, birth_date, language, loyalty_tier, city) select n, 'S', '1990-01-01', 'tr', 'standard', $1 from generate_series(20001, 20010) n", elsewhere); err != nil {
		t.Fatal(err)
	}
	id := ready(t, conn)
	r := review(t, conn, id)
	if n := r.Channels[broker.SMS].Counts.Sending; n != 28 {
		t.Fatalf("%d SMS, want 28", n)
	}
	if _, err := conn.Exec(ctx, "update channel_consents set allowed = false where channel = 'sms'"); err != nil {
		t.Fatal(err)
	}
	var changed *campaign.Changed
	if _, err := campaign.Approve(ctx, conn, id, r.ID, true, now); !errors.As(err, &changed) || len(changed.Left) != 20 || changed.LeftCount != 28 || changed.JoinedCount != 0 {
		t.Errorf("%+v: %v", changed, err)
	}
}

// A campaign that was approved before there were reviews has its rows and no
// review. Its rule keeps the dates of that moment.
func TestACampaignFromBeforeTheReviewsKeepsItsDates(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	days := 30
	quiet := segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
		{ID: "c1", Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: &days}}}}
	if _, _, err := campaign.SetSegment(ctx, conn, id, quiet, both, nil, now); err != nil {
		t.Fatal(err)
	}
	if _, err := approve(ctx, conn, id, true, now); err != nil {
		t.Fatal(err)
	}
	want := look(t, conn, id, now).Rule
	if _, err := conn.Exec(ctx, "delete from reviews"); err != nil {
		t.Fatal(err)
	}
	if got := look(t, conn, id, now.AddDate(0, 0, 100)).Rule; got != want || !strings.Contains(got, "2026") {
		t.Errorf("a hundred days later the rule is\n%s\nwant\n%s", got, want)
	}
}

// What a customer does after the review was opened is not looked at: the
// audience is that of the moment that was shown.
func TestAReviewIsOfOneMoment(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	days := 30
	quiet := segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
		{ID: "c1", Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: &days}}}}
	if _, _, err := campaign.SetSegment(ctx, conn, id, quiet, both, nil, now); err != nil {
		t.Fatal(err)
	}
	texts(t, conn, id)
	// Somebody who bought before that, so that the rule leaves somebody out.
	if _, err := conn.Exec(ctx, "insert into customer_events (customer_id, type, occurred_at) values (6, 'purchase', $1)", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	r := review(t, conn, id)
	if _, err := conn.Exec(ctx, "insert into customer_events (customer_id, type, occurred_at) values (4, 'purchase', $1)", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, id, r.ID, true, now.Add(2*time.Minute)); err != nil {
		t.Errorf("a purchase after the review: %v", err)
	}
	// Whenever it is read, the rule has the dates of the review.
	if status := look(t, conn, id, now.Add(100*24*time.Hour)); status.Rule != r.Audience.Rule {
		t.Errorf("a hundred days later the rule is %q, and the review had %q", status.Rule, r.Audience.Rule)
	}
	if got := rows(t, conn, id, broker.SMS); !slices.ContainsFunc(got, func(s sent) bool { return s.customer == 4 }) {
		t.Errorf("customer 4 was in the review and gets no message: %+v", got)
	}
}

// Only the newest review can be approved, and only for half an hour.
func TestWhichReviewCanBeApproved(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id, other := ready(t, conn), ready(t, conn)
	if _, err := campaign.Approve(ctx, conn, id, 1, true, now); !errors.Is(err, campaign.ErrReviewOver) {
		t.Errorf("without a review: %v", err)
	}
	first := review(t, conn, id)
	second := review(t, conn, id)
	theirs := review(t, conn, other)
	for what, c := range map[string]struct {
		review int64
		at     time.Time
	}{
		"one before the newest":        {first.ID, now},
		"one of another campaign":      {theirs.ID, now},
		"one that is not there":        {999, now},
		"the newest, after its time":   {second.ID, now.Add(30 * time.Minute)},
		"the newest, a day afterwards": {second.ID, now.Add(24 * time.Hour)},
	} {
		if _, err := campaign.Approve(ctx, conn, id, c.review, true, c.at); !errors.Is(err, campaign.ErrReviewOver) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := campaign.Approve(ctx, conn, id, second.ID, true, now.Add(30*time.Minute-time.Microsecond)); err != nil {
		t.Errorf("the newest, in its last moment: %v", err)
	}
	if _, err := campaign.Approve(ctx, conn, 999, 1, true, now); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("a campaign that does not exist: %v", err)
	}
}

// Everything that a person has to have seen is in one list, and without its
// acceptance nothing is sent. What was accepted is written down.
func TestWhatHasToBeAccepted(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief+", pazartesi sabahı")
	rule := in(here)
	rule.Rule.Conditions = append(rule.Rule.Conditions, segment.Condition{ID: "c2", Type: segment.Event, Event: segment.Visit, Operator: segment.NotHappened})
	reading := readBrief(t, conn, answering(t, "filtered", rule.Rule, phrase("Oradaki", "audience", "mapped", "c1", "c2"),
		phrase("podcast dinleyen müşterilere", "audience", "unsupported"), phrase("%10 indirim", "offer", "mapped")), id)
	if _, _, err := campaign.DropPhrase(ctx, conn, id, reading.Version, 1, now); err != nil {
		t.Fatal(err)
	}
	texts(t, conn, id) // says nothing of the offer
	r := review(t, conn, id)
	if got := kindsOf(r.ToAccept); got != "assumed_window 30, unused_text pazartesi sabahı, sms offer_not_in_text %10, email offer_not_in_text %10" && got != "unused_text pazartesi sabahı, assumed_window 30, sms offer_not_in_text %10, email offer_not_in_text %10" {
		t.Errorf("to be accepted: %s", got)
	}
	for _, i := range r.ToAccept {
		if i.Text == "" {
			t.Errorf("a point without words: %+v", i)
		}
	}
	// Each condition in words, for the phrases that point to it.
	if c := r.Audience.Conditions; len(c) != 2 || !strings.Contains(c["c1"], here) || !strings.Contains(r.Audience.Rule, "- "+c["c1"]) || !strings.Contains(c["c2"], "2026") {
		t.Errorf("the conditions: %q", c)
	}
	if len(r.Audience.Phrases) != 3 || r.Audience.Phrases[1].Resolution != audience.Dropped {
		t.Errorf("the phrases: %+v", r.Audience.Phrases)
	}
	if _, err := campaign.Approve(ctx, conn, id, r.ID, false, now); !errors.Is(err, campaign.ErrNotAccepted) {
		t.Errorf("without accepting: %v", err)
	}
	if n := count(t, conn, "select count(*) from deliveries"); n != 0 {
		t.Errorf("%d messages were written without accepting", n)
	}
	if _, err := campaign.Approve(ctx, conn, id, r.ID, true, now); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := conn.QueryRow(ctx, "select acknowledgements from reviews where id = $1", r.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var accepted []campaign.Item
	if err := json.Unmarshal(raw, &accepted); err != nil || kindsOf(accepted) != kindsOf(r.ToAccept) {
		t.Errorf("accepted: %s, %v", raw, err)
	}

	// "Everyone" is asked for before the review, and is written down too.
	all := ready(t, conn)
	if _, _, err := campaign.SetSegment(ctx, conn, all, segment.Segment{Scope: segment.Everyone}, both, nil, now); err != nil {
		t.Fatal(err)
	}
	texts(t, conn, all)
	if _, err := campaign.OpenReview(ctx, conn, all, 0, false, now); !errors.Is(err, campaign.ErrEveryone) {
		t.Errorf("everyone, without the word for it: %v", err)
	}
	if _, err := approve(ctx, conn, all, true, now); err != nil {
		t.Fatal(err)
	}
	if n := count(t, conn, "select count(*) from reviews where campaign_id = $1 and acknowledgements -> 0 ->> 'kind' = 'everyone'", all); n != 1 {
		t.Error("nobody wrote down that everyone was meant")
	}
}

// Another rule or another offer does not take a text away. It is stale, the
// campaign and the review say so, and it can be sent when that is accepted.
// Switching a channel off and on does not make it stale.
func TestAStaleTextIsAskedAbout(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	stale := func() (out []string) {
		status := look(t, conn, id, now)
		for _, channel := range both {
			if c := status.Texts[channel].Current; c == nil || c.Stale {
				out = append(out, channel)
			}
		}
		return out
	}
	set := func(s segment.Segment, channels []string, offer *audience.Offer) {
		t.Helper()
		if _, _, err := campaign.SetSegment(ctx, conn, id, s, channels, offer, now); err != nil {
			t.Fatal(err)
		}
	}
	set(in(here), []string{broker.SMS}, nil)
	set(in(here), both, nil)
	if got := stale(); got != nil {
		t.Errorf("after a channel was switched off and on: %v are stale", got)
	}
	set(in(here), both, &audience.Offer{Discount: "%20"})
	if got := stale(); !slices.Equal(got, both) {
		t.Errorf("after another offer: %v are stale", got)
	}
	set(in(here), both, &audience.Offer{})
	if got := stale(); got != nil {
		t.Errorf("after the old offer again: %v are stale", got)
	}
	set(in(elsewhere), both, nil)
	if _, err := campaign.SetContent(ctx, conn, id, broker.Email, "Yeni", "Yeni metin", now); err != nil {
		t.Fatal(err)
	}
	if got := stale(); !slices.Equal(got, []string{broker.SMS}) {
		t.Errorf("after another rule and a new e-mail: %v are stale", got)
	}
	r := review(t, conn, id)
	if got := kindsOf(r.ToAccept); got != "sms "+campaign.StaleText {
		t.Errorf("to be accepted: %s", got)
	}
	if _, err := campaign.Approve(ctx, conn, id, r.ID, true, now); err != nil {
		t.Errorf("a stale text that was accepted: %v", err)
	}
}

// How many people the rule has, on each channel and for each condition.
func TestTheReachOfAnAudience(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	r, err := campaign.ReadReach(ctx, conn, id, now)
	if err != nil || r.Matched != 5 || r.Channels[broker.SMS].Sending != 3 || r.Channels[broker.Email].NoAddress != 1 {
		t.Errorf("%+v, %v", r, err)
	}
	// The only condition is compared with every customer: two live elsewhere.
	if got := r.Conditions["c1"]; got.People != 2 || got.Note != "" {
		t.Errorf("the only condition: %+v", got)
	}
	age, old := int64(18), int64(119)
	two := func(match segment.Match, second *int64) {
		t.Helper()
		s := in(here)
		s.Rule.Match = match
		s.Rule.Conditions = append(s.Rule.Conditions, segment.Condition{ID: "c2", Type: segment.Number, Field: segment.Age, Operator: segment.AtLeast, Value: second})
		if _, _, err := campaign.SetSegment(ctx, conn, id, s, both, nil, now); err != nil {
			t.Fatal(err)
		}
		if r, err = campaign.ReadReach(ctx, conn, id, now); err != nil {
			t.Fatal(err)
		}
	}
	two(segment.All, &age)
	if r.Matched != 5 || r.Conditions["c1"].People != 2 || r.Conditions["c2"].People != 0 || !strings.Contains(r.Conditions["c2"].Note, "kimseyi elemiyor") {
		t.Errorf("all of two: %+v", r)
	}
	two(segment.Any, &age)
	if r.Matched != 7 || r.Conditions["c1"].People != 0 || !strings.Contains(r.Conditions["c1"].Note, "kimse eklenmiyor") || r.Conditions["c2"].People != 2 {
		t.Errorf("any of two: %+v", r)
	}
	two(segment.All, &old)
	if r.Matched != 0 || !strings.Contains(r.Conditions["c2"].Note, "neredeyse herkesi") {
		t.Errorf("nobody is that old: %+v", r)
	}
	two(segment.Any, &old)
	if r.Matched != 5 || !strings.Contains(r.Conditions["c1"].Note, "neredeyse tamamı") {
		t.Errorf("everybody because of one: %+v", r)
	}
	if r.Everyone || r.Customers != 7 {
		t.Errorf("five of seven are not everyone: %+v", r)
	}
	// Every customer: there is no condition to say anything about.
	if _, _, err := campaign.SetSegment(ctx, conn, id, segment.Segment{Scope: segment.Everyone}, both, nil, now); err != nil {
		t.Fatal(err)
	}
	if r, err = campaign.ReadReach(ctx, conn, id, now); err != nil || r.Matched != 7 || r.Customers != 7 || !r.Everyone || r.Conditions == nil || len(r.Conditions) != 0 || r.Channels[broker.SMS].Matched != 7 {
		t.Errorf("everyone: %+v, %v", r, err)
	}
	// The page shows for "everyone" what it shows for a condition.
	if v := look(t, conn, id, now).Audience; v == nil || v.Conditions[audience.EveryoneID] != "Bütün müşteriler." {
		t.Errorf("the words for everyone: %+v", v)
	}
	if _, err := campaign.ReadReach(ctx, conn, 999, now); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("a campaign that does not exist: %v", err)
	}
	if _, err := campaign.ReadReach(ctx, conn, draftWith(t, conn, brief), now); !strings.Contains(problem(err), "no audience") {
		t.Errorf("a campaign without an audience: %v", err)
	}
}

// A rule that leaves nobody out is everyone, whatever it looks like: the word
// for that is asked for, and is written down with what was accepted.
func TestARuleThatSelectsEverybody(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	everybody := segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
		{ID: "c1", Type: segment.Attribute, Field: "language", Operator: segment.In, Values: []string{"tr", "en"}}}}}
	version, _, err := campaign.SetSegment(ctx, conn, id, everybody, both, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	texts(t, conn, id)
	if r, err := campaign.ReadReach(ctx, conn, id, now); err != nil || !r.Everyone || r.Matched != 7 {
		t.Errorf("the reach: %+v, %v", r, err)
	}
	if _, err := campaign.OpenReview(ctx, conn, id, 0, false, now); !errors.Is(err, campaign.ErrEveryone) {
		t.Errorf("without the word: %v", err)
	}
	// The word was given for another audience than the campaign has.
	if _, err := campaign.OpenReview(ctx, conn, id, version-1, true, now); !errors.Is(err, campaign.ErrMoved) {
		t.Errorf("the word for another audience: %v", err)
	}
	r, err := campaign.OpenReview(ctx, conn, id, version, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, id, r.ID, true, now); err != nil {
		t.Fatal(err)
	}
	if n := count(t, conn, "select count(*) from reviews where acknowledgements @> '[{\"kind\": \"everyone\"}]'"); n != 1 {
		t.Error("what was accepted does not say everyone")
	}
	// One more customer whom it leaves out, and it is a rule like another one.
	if _, err := conn.Exec(ctx, "insert into customers (id, last_name, birth_date, language, loyalty_tier) values (8, 'H', '1990-01-01', 'de', 'standard')"); err != nil {
		t.Fatal(err)
	}
	other := ready(t, conn)
	if _, _, err := campaign.SetSegment(ctx, conn, other, everybody, both, nil, now); err != nil {
		t.Fatal(err)
	}
	texts(t, conn, other)
	seven, err := campaign.OpenReview(ctx, conn, other, 0, false, now)
	if err != nil {
		t.Fatalf("seven of eight: %v", err)
	}
	// Nobody can reach the eighth, so the messages stay the same when the rule
	// has them too. It is everyone all the same, and nobody has said the word.
	if _, err := conn.Exec(ctx, "update customers set language = 'en' where id = 8"); err != nil {
		t.Fatal(err)
	}
	var changed *campaign.Changed
	if _, err := campaign.Approve(ctx, conn, other, seven.ID, true, now); !errors.As(err, &changed) || !changed.Everyone || !changed.EveryoneNow || changed.LeftCount != 0 || changed.JoinedCount != 0 || changed.Texts != 0 || changed.Edited {
		t.Errorf("all eight at the approval: %+v, %v", changed, err)
	}
}

// Nearly everyone needs the word as well, by those who match and not by those
// who can be reached, and what is written down says how many it is.
func TestARuleThatSelectsNearlyEverybody(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	do := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// 5 of 7 live here; with 13 more it is 18 of 20.
	do("insert into customers (id, last_name, birth_date, language, loyalty_tier, city) select n, 'S', '1990-01-01', 'tr', 'standard', $1 from generate_series(101, 113) n", here)
	id := ready(t, conn)
	if r, err := campaign.ReadReach(ctx, conn, id, now); err != nil || !r.Everyone || r.Matched != 18 || r.Customers != 20 {
		t.Errorf("the reach: %+v, %v", r, err)
	}
	if _, err := campaign.OpenReview(ctx, conn, id, 0, false, now); !errors.Is(err, campaign.ErrEveryone) {
		t.Errorf("18 of 20 without the word: %v", err)
	}
	r, err := campaign.OpenReview(ctx, conn, id, 0, true, now)
	if err != nil || r.Customers != 20 || r.Channels[broker.SMS].Counts.Matched != 18 {
		t.Fatalf("%+v, %v", r, err)
	}
	// One more elsewhere, and it is 18 of 21: the word was for something else.
	do("insert into customers (id, last_name, birth_date, language, loyalty_tier, city) values (120, 'S', '1990-01-01', 'tr', 'standard', $1)", elsewhere)
	var changed *campaign.Changed
	if _, err := campaign.Approve(ctx, conn, id, r.ID, true, now); !errors.As(err, &changed) || !changed.Everyone || changed.EveryoneNow || changed.LeftCount+changed.JoinedCount+changed.Texts != 0 {
		t.Errorf("18 of 21 at the approval: %+v, %v", changed, err)
	}
	if _, err := campaign.OpenReview(ctx, conn, id, 0, false, now); err != nil {
		t.Errorf("18 of 21 without the word: %v", err)
	}
	do("delete from customers where id = 120")
	if r, err = campaign.OpenReview(ctx, conn, id, 0, true, now); err != nil {
		t.Fatal(err)
	}
	// Another customer whom nobody can reach lives here now. What is written down is
	// what was shown, and that is the numbers of the review.
	do("insert into customers (id, last_name, birth_date, language, loyalty_tier, city) values (121, 'S', '1990-01-01', 'tr', 'standard', $1)", here)
	// The sentence about everyone is no item of the list, so there is nothing to accept.
	if _, err := campaign.Approve(ctx, conn, id, r.ID, false, now); err != nil {
		t.Fatal(err)
	}
	if n := count(t, conn, `select count(*) from reviews where acknowledgements = '[{"kind": "everyone", "text": "Kampanya neredeyse herkese gider: 20 müşteriden 18 müşteri."}]'`); n != 1 {
		t.Error("what was accepted does not say how many")
	}
}

// Without a single customer a rule is not everyone, and there is nobody.
func TestARuleWithoutCustomers(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := conn.Exec(ctx, "delete from customers"); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.OpenReview(ctx, conn, ready(t, conn), 0, false, now); !errors.Is(err, campaign.ErrEmpty) {
		t.Errorf("%v, want that there is nobody", err)
	}
}

// Somebody else has approved from a newer review. Whoever approves an older
// one, or none, is told so: what went out is not what they saw. The one who
// approved is told that it was done.
func TestAnApprovalOfAnotherReview(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	first, second := review(t, conn, id), review(t, conn, id)
	if _, err := campaign.Approve(ctx, conn, id, second.ID, true, now); err != nil {
		t.Fatal(err)
	}
	of := review(t, conn, ready(t, conn))
	for what, other := range map[string]int64{"an older one": first.ID, "one of another campaign": of.ID, "one that is none": 999, "none": 0} {
		if a, err := campaign.Approve(ctx, conn, id, other, true, now); !errors.Is(err, campaign.ErrApprovedOther) || a.Already {
			t.Errorf("%s: %+v, %v", what, a, err)
		}
	}
	for _, at := range []time.Time{now, now.Add(time.Hour)} {
		if a, err := campaign.Approve(ctx, conn, id, second.ID, true, at); err != nil || !a.Already {
			t.Errorf("the same one: %+v, %v", a, err)
		}
	}
	if n := count(t, conn, "select count(*) from deliveries where campaign_id = $1", id); n != 6 {
		t.Errorf("%d rows, want 6", n)
	}
	// From before there were reviews.
	if _, err := conn.Exec(ctx, "update reviews set approved_at = null where campaign_id = $1", id); err != nil {
		t.Fatal(err)
	}
	if a, err := campaign.Approve(ctx, conn, id, 0, true, now); err != nil || !a.Already {
		t.Errorf("a campaign without an approved review: %+v, %v", a, err)
	}
}

// The one who comes second waits for the campaign and is then told of the
// approval it waited for.
func TestTwoReviewsAreApprovedAtTheSameMoment(t *testing.T) {
	ctx := context.Background()
	conn, database := openAt(t)
	id := ready(t, conn)
	first, second := review(t, conn, id), review(t, conn, id)
	release := held(t, conn, id)
	type result struct {
		approval campaign.Approval
		err      error
	}
	ask := func(db *pgx.Conn, review int64) chan result {
		out := make(chan result, 1)
		go func() {
			a, err := campaign.Approve(ctx, db, id, review, true, now)
			out <- result{a, err}
		}()
		return out
	}
	newer := ask(testdb.Connect(t, database), second.ID)
	waiting(t, database, 1)
	older := ask(testdb.Connect(t, database), first.ID)
	waiting(t, database, 2)
	release()
	if r := <-newer; r.err != nil || r.approval.Already {
		t.Errorf("the newer review: %+v", r)
	}
	if r := <-older; !errors.Is(r.err, campaign.ErrApprovedOther) {
		t.Errorf("the older review: %+v", r)
	}
}

// The longest SMS is not always the one that costs most: a letter outside of
// the basic alphabet makes a short one two.
func TestTheMostAnSMSIsChargedAs(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	for id, name := range map[int]string{1: "Ayşegül", 2: "Alexander Maximilian Johann", 4: "Ali"} {
		if _, err := conn.Exec(ctx, "update customers set first_name = $2 where id = $1", id, name); err != nil {
			t.Fatal(err)
		}
	}
	// One of the two with the shared phone is greeted without a name, so
	// that phone is taken from the other.
	if _, err := conn.Exec(ctx, "update customers set phone = null where id = 3"); err != nil {
		t.Fatal(err)
	}
	id := ready(t, conn)
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "Merhaba {{first_name}}, indirim devam ediyor, hepinizi bekleriz.", now); err != nil {
		t.Fatal(err)
	}
	r := review(t, conn, id)
	if sms := r.Channels[broker.SMS]; sms.Longest.Parts != 1 || sms.Longest.Name != "Alexander Maximilian Johann" || sms.MostParts != 2 {
		t.Errorf("the longest: %+v, the most parts: %d", sms.Longest, sms.MostParts)
	}
	if said, err := json.Marshal(r.Channels[broker.Email]); err != nil || strings.Contains(string(said), "most_parts") {
		t.Errorf("an e-mail is charged as SMS: %s, %v", said, err)
	}
}

// While a new text is being written there is nothing to look at. When it did
// not come out right, the one before it goes out, and that has to be seen.
func TestAReviewWhileATextIsWritten(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	asked := start(t, conn, id, broker.SMS)
	if _, err := campaign.OpenReview(ctx, conn, id, 0, false, now); !errors.Is(err, campaign.ErrWriting) {
		t.Errorf("while the SMS is written: %v", err)
	}
	// One that a process left behind stops nothing.
	if r, err := campaign.OpenReview(ctx, conn, id, 0, false, now.Add(campaign.Abandoned+time.Second)); err != nil || kindsOf(r.ToAccept) != "sms "+campaign.NewerFailed {
		t.Errorf("long after: %q, %v; want to be told that the text before it goes out", kindsOf(r.ToAccept), err)
	}
	if written, err := asked.Finish(ctx, conn, author(&reader{answer: llm.Answer{StopReason: llm.Refusal, Refused: "cyber"}}), quietly); err != nil || written.Outcome != writer.Refused {
		t.Fatalf("%+v, %v", written, err)
	}
	r, err := campaign.OpenReview(ctx, conn, id, 0, false, now)
	if err != nil || kindsOf(r.ToAccept) != "sms "+campaign.NewerFailed {
		t.Errorf("after a text that failed: %q, %v", kindsOf(r.ToAccept), err)
	}
	// The channel is switched off: its text is nobody's business.
	start(t, conn, id, broker.SMS)
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.Email}, nil, now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.OpenReview(ctx, conn, id, 0, false, now); err != nil {
		t.Errorf("a text for a channel that is off: %v", err)
	}
}

func TestTheListOfCampaigns(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if all, err := campaign.List(ctx, conn); err != nil || all == nil || len(all) != 0 {
		t.Errorf("no campaign: %+v, %v", all, err)
	}
	first, second := ready(t, conn), draftWith(t, conn, brief)
	if _, err := approve(ctx, conn, first, false, now); err != nil {
		t.Fatal(err)
	}
	all, err := campaign.List(ctx, conn)
	if err != nil || len(all) != 2 || all[0].ID != second || all[0].Brief != brief || all[0].Status != "draft" || all[1].ID != first || all[1].Status != "sending" || all[1].Planned != 6 || all[1].CreatedAt.IsZero() {
		t.Errorf("%+v, %v", all, err)
	}
	// Of more than a hundred it has the newest hundred.
	if _, err := conn.Exec(ctx, "insert into campaigns (brief) select 'one more' from generate_series(1, 100)"); err != nil {
		t.Fatal(err)
	}
	if all, err = campaign.List(ctx, conn); err != nil || len(all) != 100 || all[99].ID != second+1 {
		t.Errorf("%d campaigns, %v", len(all), err)
	}
}

// The subject has no name in it and is the same for everybody. The longest
// e-mail is then the one with the longest text.
func TestTheLongestMailWithOneSubject(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	if _, err := campaign.SetContent(ctx, conn, id, broker.Email, "Size özel", "Merhaba {{first_name}}, indirim başladı.", now); err != nil {
		t.Fatal(err)
	}
	// The first of them, so that the order they come in does not help.
	if _, err := conn.Exec(ctx, `update customers set first_name = case when id =
		(select min(customer_id) from channel_reach where channel = 'email' and unreachable_reason is null) then 'Abdurrahman Gazi Muhammed' else 'Al' end`); err != nil {
		t.Fatal(err)
	}
	mail := review(t, conn, id).Channels[broker.Email]
	if mail.Longest == nil || mail.Typical == nil || !strings.HasPrefix(mail.Longest.Body, "Merhaba Abdurrahman Gazi Muhammed,") || mail.Typical.Body == mail.Longest.Body || mail.Longest.Letters != len([]rune("Size özel")) {
		t.Errorf("typical %+v, longest %+v", mail.Typical, mail.Longest)
	}
}
