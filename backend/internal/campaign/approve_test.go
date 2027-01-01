package campaign_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/content"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// An approval writes one row for every address that can be written to, with
// the text as its customer gets it, and the first message of each row, and
// says what became of everybody the rule selects.
func TestAnApprovalWritesWhoGetsWhat(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	approval, err := campaign.Approve(ctx, conn, id, false, now)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]campaign.Counts{
		// 1 and 3 share a phone and 1 stands for it; 5 withdrew.
		broker.SMS: {Matched: 5, NoConsent: 1, Duplicate: 1, Sending: 3},
		// 4 has no e-mail address; 5 never consented.
		broker.Email: {Matched: 5, NoAddress: 1, NoConsent: 1, Sending: 3},
	}
	if approval.Already || len(approval.Channels) != 2 || approval.Channels[broker.SMS] != want[broker.SMS] || approval.Channels[broker.Email] != want[broker.Email] {
		t.Errorf("the approval: %+v, want %+v", approval, want)
	}

	sms := rows(t, conn, id, broker.SMS)
	wantSMS := []sent{
		// The phone of two customers: nobody is greeted by name.
		{1, "905321110001", "", "Merhaba Değerli müşterimiz, indirim başladı." + content.OptOut},
		// No first name.
		{2, "905321110002", "", "Merhaba Değerli müşterimiz, indirim başladı." + content.OptOut},
		{4, "905321110004", "", "Merhaba Deniz, indirim başladı." + content.OptOut},
	}
	if len(sms) != len(wantSMS) {
		t.Fatalf("the SMS rows: %+v, want %+v", sms, wantSMS)
	}
	for i := range sms {
		if sms[i] != wantSMS[i] {
			t.Errorf("SMS row %d: %+v, want %+v", i, sms[i], wantSMS[i])
		}
	}
	mail := rows(t, conn, id, broker.Email)
	wantMail := []sent{
		{1, "a@example.com", "Ayşe, size özel", "Merhaba Ayşe!" + content.Store},
		{2, "b@example.com", "Değerli müşterimiz, size özel", "Merhaba Değerli müşterimiz!" + content.Store},
		// The address of a second customer, who is not in this audience:
		// whoever opens the message may be the other one.
		{3, "c@example.com", "Değerli müşterimiz, size özel", "Merhaba Değerli müşterimiz!" + content.Store},
	}
	if len(mail) != len(wantMail) {
		t.Fatalf("the e-mail rows: %+v, want %+v", mail, wantMail)
	}
	for i := range mail {
		if mail[i] != wantMail[i] {
			t.Errorf("e-mail row %d: %+v, want %+v", i, mail[i], wantMail[i])
		}
	}

	if n := count(t, conn, "select count(*) from outbox o join deliveries d on d.id = o.delivery_id where d.campaign_id = $1 and o.routing_key = 'send.' || d.channel", id); n != 6 {
		t.Errorf("%d messages are in the outbox for six rows", n)
	}
	status, err := campaign.Read(ctx, conn, id, now)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != "sending" || status.Deliveries[broker.SMS]["queued"] != 3 || status.Deliveries[broker.Email]["queued"] != 3 {
		t.Errorf("the campaign after its approval: %+v", status)
	}
	if !strings.Contains(status.Rule, here) {
		t.Errorf("the rule in words does not name the city: %q", status.Rule)
	}
}

// The audience is who the rule selects at the moment of the approval, not
// at the moment the rule was written and not by the clock of the machine.
// That moment stays the one the rule is told with.
func TestAnApprovalRunsTheRuleAsOfItsMoment(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	// Three months back, so that the clock of the machine would find nobody.
	then := now.AddDate(0, -3, 0)
	for customer, at := range map[int]time.Time{
		1: then.AddDate(0, 0, -29), // inside the thirty days
		2: then.AddDate(0, 0, -31), // before them
		4: then.AddDate(0, 0, 1),   // after the moment
	} {
		if _, err := conn.Exec(ctx, "insert into customer_events (customer_id, type, occurred_at) values ($1, 'visit', $2)", customer, at); err != nil {
			t.Fatal(err)
		}
	}
	thirty := 30
	visited := segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
		{ID: "c1", Type: "event", Event: segment.Visit, Operator: segment.Happened, WithinDays: &thirty},
	}}}
	id, err := campaign.Create(ctx, conn, "a brief")
	if err != nil {
		t.Fatal(err)
	}
	// Written a week before the approval.
	if _, _, err := campaign.SetSegment(ctx, conn, id, visited, []string{broker.SMS}, nil, then.AddDate(0, 0, -7)); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "hello", now); err != nil {
		t.Fatal(err)
	}
	draft, err := campaign.Read(ctx, conn, id, then)
	if err != nil {
		t.Fatal(err)
	}
	later, err := campaign.Read(ctx, conn, id, then.AddDate(0, 0, 7))
	if err != nil {
		t.Fatal(err)
	}
	if draft.Rule == later.Rule {
		t.Fatalf("the rule of a draft is told the same a week later, so it names no date: %q", draft.Rule)
	}

	approval, err := campaign.Approve(ctx, conn, id, false, then)
	if err != nil || approval.Channels[broker.SMS] != (campaign.Counts{Matched: 1, Sending: 1}) {
		t.Fatalf("the approval: %+v, %v, want the one customer with a visit in the thirty days before it", approval, err)
	}
	if got := rows(t, conn, id, broker.SMS); len(got) != 1 || got[0].customer != 1 {
		t.Errorf("the rows: %+v, want one for customer 1", got)
	}
	for _, at := range []time.Time{then, then.AddDate(0, 0, 7), now} {
		status, err := campaign.Read(ctx, conn, id, at)
		if err != nil {
			t.Fatal(err)
		}
		if status.Rule != draft.Rule {
			t.Errorf("the rule of the approved campaign, read at %s:\n%s\nwant the rule as it was run:\n%s", at.Format(time.DateOnly), status.Rule, draft.Rule)
		}
	}
}

// A second approval changes nothing. It is told how many messages each
// channel has, and nothing about the numbers nobody kept.
func TestASecondApprovalChangesNothing(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	if _, err := campaign.Approve(ctx, conn, id, false, now); err != nil {
		t.Fatal(err)
	}
	again, err := campaign.Approve(ctx, conn, id, false, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	three := campaign.Counts{Sending: 3, SendingOnly: true}
	if !again.Already || len(again.Channels) != 2 || again.Channels[broker.SMS] != three || again.Channels[broker.Email] != three {
		t.Errorf("the second approval: %+v, want the three rows of each channel, nothing else, and the mark that it was approved before", again)
	}
	// What is not known is not in the answer: a zero would be a number.
	said, err := json.Marshal(again)
	if err != nil {
		t.Fatal(err)
	}
	if string(said) != `{"already":true,"channels":{"email":{"sending":3},"sms":{"sending":3}}}` {
		t.Errorf("the second approval as JSON: %s", said)
	}

	// A channel that got no message is a channel of the campaign all the same.
	quiet, err := campaign.Create(ctx, conn, "a brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, quiet, in(elsewhere), both, nil, now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, quiet, broker.SMS, "", "hello", now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, quiet, broker.Email, "Offer", "hello", now); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "update channel_consents set allowed = false where channel = 'email'"); err != nil {
		t.Fatal(err)
	}
	first, err := campaign.Approve(ctx, conn, quiet, false, now)
	if err != nil || first.Channels[broker.Email] != (campaign.Counts{Matched: 2, NoConsent: 2}) || first.Channels[broker.SMS].Sending != 2 {
		t.Fatalf("an approval that writes to one channel of two: %+v, %v", first, err)
	}
	again, err = campaign.Approve(ctx, conn, quiet, false, now)
	if err != nil || len(again.Channels) != 2 || again.Channels[broker.Email] != (campaign.Counts{SendingOnly: true}) || again.Channels[broker.SMS] != (campaign.Counts{Sending: 2, SendingOnly: true}) {
		t.Errorf("the second approval of it: %+v, %v, want two messages by SMS and none by e-mail", again, err)
	}
	if n := count(t, conn, "select count(*) from deliveries where campaign_id = $1", quiet); n != 2 {
		t.Errorf("that campaign has %d rows after two approvals, want 2", n)
	}
	if n := count(t, conn, "select count(*) from deliveries where campaign_id = $1", id); n != 6 {
		t.Errorf("the campaign has %d rows after two approvals, want 6", n)
	}
	if n := count(t, conn, "select count(*) from outbox"); n != 8 {
		t.Errorf("the outbox has %d messages after two approvals of each campaign, want 8", n)
	}
}

// Two clicks on the approval at the same moment: one approves, and the other
// is told that it was done, as if it had come an hour later.
func TestTwoApprovalsAtTheSameMoment(t *testing.T) {
	ctx := context.Background()
	conn, database := openAt(t)
	id := ready(t, conn)

	release := held(t, conn, id)
	type result struct {
		approval campaign.Approval
		err      error
	}
	results := make(chan result, 2)
	for range 2 {
		other := testdb.Connect(t, database)
		go func() {
			approval, err := campaign.Approve(ctx, other, id, false, now)
			results <- result{approval, err}
		}()
	}
	// Both are under way before either can finish.
	waiting(t, database, 2)
	release()

	first, repeated := 0, 0
	for range 2 {
		r := <-results
		switch {
		case r.err != nil:
			t.Errorf("one of two approvals at the same moment: %v", r.err)
		case r.approval.Already:
			repeated++
		default:
			first++
		}
	}
	if first != 1 || repeated != 1 {
		t.Errorf("%d approvals approved and %d were told that it was done, want one of each", first, repeated)
	}
	if n := count(t, conn, "select count(*) from deliveries where campaign_id = $1", id); n != 6 {
		t.Errorf("the campaign has %d rows after two approvals at the same moment, want 6", n)
	}
}

// A new rule and a new text that arrive while the approval is under way wait
// for it, and are then refused: what was approved is what is sent.
func TestAChangeDuringAnApprovalIsRefused(t *testing.T) {
	ctx := context.Background()
	conn, database := openAt(t)
	id := ready(t, conn)

	release := held(t, conn, id)
	approved := make(chan error, 1)
	approving := testdb.Connect(t, database)
	go func() {
		_, err := campaign.Approve(ctx, approving, id, false, now)
		approved <- err
	}()
	// The approval is first in the line for the campaign.
	waiting(t, database, 1)
	newRule, newText := make(chan error, 1), make(chan error, 1)
	second, third := testdb.Connect(t, database), testdb.Connect(t, database)
	go func() {
		_, _, err := campaign.SetSegment(ctx, second, id, in(elsewhere), both, nil, now)
		newRule <- err
	}()
	go func() {
		_, err := campaign.SetContent(ctx, third, id, broker.SMS, "", "another text", now)
		newText <- err
	}()
	waiting(t, database, 3)
	release()

	if err := <-approved; err != nil {
		t.Fatalf("the approval: %v", err)
	}
	if err := <-newRule; !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("a new rule during the approval: %v, want the word that the campaign is approved", err)
	}
	if err := <-newText; !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("a new text during the approval: %v, want the word that the campaign is approved", err)
	}
	if n := count(t, conn, "select (select count(*) from segment_versions where campaign_id = $1) + (select count(*) from content_versions where campaign_id = $1)", id); n != 3 {
		t.Errorf("the campaign has %d versions of its rule and texts, want the rule and the two texts it was approved with", n)
	}
	if got := rows(t, conn, id, broker.SMS); len(got) != 3 || !strings.Contains(got[0].body, "indirim") {
		t.Errorf("the SMS rows: %+v, want three with the text that was approved", got)
	}
}

// Nothing can be approved that is not there: no campaign, no audience, no text.
func TestAnApprovalNeedsAnAudienceAndTexts(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := campaign.Approve(ctx, conn, 999, false, now); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("a campaign that does not exist: %v", err)
	}

	bare, err := campaign.Create(ctx, conn, "a brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, bare, false, now); !wrong(err) {
		t.Errorf("a campaign without an audience: %v", err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, bare, in(here), both, nil, now); err != nil {
		t.Fatal(err)
	}
	// Without either text it is told the same thing every time: the first
	// of its channels that has none. Two hundred times, because the order of
	// a Go map is not even: of two entries, the one written first comes first
	// seven times in eight, and thirty tries can all look right by chance.
	for range 200 {
		if _, err := campaign.Approve(ctx, conn, bare, false, now); !wrong(err) || !strings.Contains(err.Error(), "sms") {
			t.Fatalf("a campaign without its texts: %v, want the word that the SMS text is missing", err)
		}
	}
	if _, err := campaign.SetContent(ctx, conn, bare, broker.SMS, "", "hello", now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, bare, false, now); !wrong(err) || !strings.Contains(err.Error(), "email") {
		t.Errorf("a campaign without its e-mail text: %v", err)
	}
	nothingWritten(t, conn)
}

// A text belongs to the audience it was written for: a new rule takes the texts
// of the old one away.
func TestAnApprovalRefusesTheTextsOfAnotherAudience(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	stale := ready(t, conn)
	var oldSMS, oldMail int64
	if err := conn.QueryRow(ctx, "select current_sms_content_version_id, current_email_content_version_id from campaigns where id = $1", stale).Scan(&oldSMS, &oldMail); err != nil {
		t.Fatal(err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, stale, in(elsewhere), both, nil, now); err != nil {
		t.Fatal(err)
	}
	if n := count(t, conn, "select count(*) from campaigns where id = $1 and current_sms_content_version_id is null and current_email_content_version_id is null", stale); n != 1 {
		t.Error("a new rule left the texts of the old one with the campaign")
	}
	if _, err := campaign.Approve(ctx, conn, stale, false, now); !wrong(err) {
		t.Errorf("a campaign whose texts were written for another audience: %v", err)
	}
	// The approval looks for itself: also when the old texts are put back by
	// some other way, they are not sent to the new audience.
	if _, err := conn.Exec(ctx, "update campaigns set current_sms_content_version_id = $2, current_email_content_version_id = $3 where id = $1", stale, oldSMS, oldMail); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, stale, false, now); !wrong(err) || !strings.Contains(err.Error(), "not written for the current audience") {
		t.Errorf("old texts that were put back: %v", err)
	}
	nothingWritten(t, conn)
}

// The rule is the same one, and the text still is not for this campaign: it was
// written for another offer, or it is not finished. The API writes neither yet.
func TestAnApprovalRefusesATextThatDoesNotFit(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	for what, change := range map[string]string{
		"another offer": `update segment_versions set offer = '{"code": "YAZ20"}' where id = (select current_segment_version_id from campaigns where id = $1)`,
		"no text yet":   `update content_versions set status = 'generating' where id = (select current_sms_content_version_id from campaigns where id = $1)`,
	} {
		id := ready(t, conn)
		// A version of its own for the audience, with the same rule: the texts
		// stay, and belong to the one before.
		if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, nil, now); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, change, id); err != nil {
			t.Fatal(err)
		}
		if _, err := campaign.Approve(ctx, conn, id, false, now); !wrong(err) || !strings.Contains(err.Error(), "not written for the current audience") {
			t.Errorf("%s: %v", what, err)
		}
	}
	nothingWritten(t, conn)
}

// A stored rule that the rule language no longer accepts, as after a change of
// the catalogue: the approval says so, in words.
func TestAnApprovalChecksTheStoredRuleAgain(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	gone := ready(t, conn)
	if _, err := conn.Exec(ctx, `update segment_versions set rule = replace(rule::text, $2, 'Atlantis')::jsonb where campaign_id = $1`, gone, here); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, gone, false, now); !wrong(err) || !strings.Contains(err.Error(), "no longer") {
		t.Errorf("a stored rule with a value the catalogue does not have: %v", err)
	}
	// Reading it says the same, and does not give "no rule" for a rule that
	// cannot be told.
	if status, err := campaign.Read(ctx, conn, gone, now); err != nil || status.Rule != "" || !strings.Contains(status.RuleProblem, "Atlantis") {
		t.Errorf("reading a campaign with such a rule: %+v, %v, want the word about the value", status, err)
	}
	good := ready(t, conn)
	if status, err := campaign.Read(ctx, conn, good, now); err != nil || status.Rule == "" || status.RuleProblem != "" {
		t.Errorf("reading a campaign whose rule is in order: %+v, %v", status, err)
	}

	// A version without a rule: an audience that could not be built.
	none := ready(t, conn)
	if _, err := conn.Exec(ctx, "update segment_versions set rule = null where campaign_id = $1", none); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, none, false, now); !wrong(err) || !strings.Contains(err.Error(), "no audience") {
		t.Errorf("a campaign whose audience has no rule: %v", err)
	}
	nothingWritten(t, conn)
}

// Everybody is an audience only when the approval says that this is meant. Then
// every customer who can be written to gets the SMS.
func TestAnApprovalOfEveryCustomerHasToSaySo(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	all := ready(t, conn)
	if _, _, err := campaign.SetSegment(ctx, conn, all, segment.Segment{Scope: segment.Everyone}, []string{broker.SMS}, nil, now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, all, broker.SMS, "", "hello", now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, all, false, now); !errors.Is(err, campaign.ErrEveryone) {
		t.Errorf("every customer, without the word for it: %v", err)
	}
	nothingWritten(t, conn)

	approval, err := campaign.Approve(ctx, conn, all, true, now)
	if err != nil || approval.Channels[broker.SMS] != (campaign.Counts{Matched: 7, NoConsent: 1, Duplicate: 1, Sending: 5}) {
		t.Errorf("every customer, with the word for it: %+v, %v", approval, err)
	}
}

// Customer 5 is the only one in the audience, and cannot be written to on
// either channel.
func TestAnApprovalWithoutARecipientIsRefused(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	nobody := ready(t, conn)
	if _, err := conn.Exec(ctx, "update customers set city = $1 where id <> 5", elsewhere); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, nobody, false, now); !errors.Is(err, campaign.ErrEmpty) {
		t.Errorf("a campaign that nobody would get: %v", err)
	}
	nothingWritten(t, conn)
}

// Everybody who would get the SMS has withdrawn, and its text fits no longer name
// than theirs, not even the neutral one. Nobody gets it, so it stops no e-mail.
func TestATextThatNobodyGetsStopsNothing(t *testing.T) {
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
	approval, err := campaign.Approve(ctx, conn, id, false, now)
	if err != nil || approval.Channels[broker.SMS].Sending != 0 || approval.Channels[broker.Email].Sending == 0 {
		t.Errorf("the approval: %+v, %v; want e-mails and no SMS", approval, err)
	}
}
