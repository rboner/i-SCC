package campaign_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

var now = time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)

// The two cities of the tests: the audience lives in the first.
var here, elsewhere = catalog.Cities[0], catalog.Cities[1]

// open returns a migrated database with six customers:
//
//	1 Ayşe   phone A, e-mail a   consent for both
//	2 (none) phone B, e-mail b   consent for both, no first name
//	3 Can    phone A, e-mail c   the phone of customer 1; consent for both
//	4 Deniz  phone D, no e-mail  consent for the phone
//	5 Ece    phone E, e-mail e   consent withdrawn for the phone, never given for the e-mail
//	6 Efe    phone F, e-mail f   lives elsewhere; consent for both
func open(t *testing.T) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	conn := testdb.Connect(t, testdb.New(t))
	if err := store.Migrate(ctx, conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, sql := range []string{
		`insert into customers (id, first_name, last_name, birth_date, language, loyalty_tier, city, phone, email) values
		   (1, 'Ayşe', 'A', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110001', 'a@example.com'),
		   (2, null,   'B', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110002', 'b@example.com'),
		   (3, 'Can',  'C', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110001', 'c@example.com'),
		   (4, 'Deniz','D', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110004', null),
		   (5, 'Ece',  'E', '1990-01-01', 'tr', 'standard', '` + here + `', '905321110005', 'e@example.com'),
		   (6, 'Efe',  'F', '1990-01-01', 'tr', 'standard', '` + elsewhere + `', '905321110006', 'f@example.com')`,
		`insert into channel_consents (channel, address, allowed) values
		   ('sms', '905321110001', true), ('sms', '905321110002', true), ('sms', '905321110004', true),
		   ('sms', '905321110005', false), ('sms', '905321110006', true),
		   ('email', 'a@example.com', true), ('email', 'b@example.com', true), ('email', 'c@example.com', true), ('email', 'f@example.com', true)`,
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

// in is the rule "lives in one of these cities".
func in(cities ...string) segment.Segment {
	return segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
		{ID: "c1", Type: "attribute", Field: catalog.City, Operator: segment.In, Values: cities},
	}}}
}

var both = []string{broker.SMS, broker.Email}

// ready makes a campaign for the customers of the first city on both
// channels, with a text for each.
func ready(t *testing.T, conn *pgx.Conn) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := campaign.Create(ctx, conn, "a brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "Merhaba {{first_name}}, indirim başladı."); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.Email, "{{first_name}}, size özel", "Merhaba {{first_name}}!"); err != nil {
		t.Fatal(err)
	}
	return id
}

type sent struct {
	customer int64
	address  string
	subject  string
	body     string
}

// rows returns the rows an approval wrote for a channel, by customer.
func rows(t *testing.T, conn *pgx.Conn, id int64, channel string) []sent {
	t.Helper()
	r, err := conn.Query(context.Background(),
		"select customer_id, address, coalesce(subject, ''), body from deliveries where campaign_id = $1 and channel = $2 order by customer_id", id, channel)
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(r, func(row pgx.CollectableRow) (sent, error) {
		var s sent
		return s, row.Scan(&s.customer, &s.address, &s.subject, &s.body)
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func count(t *testing.T, conn *pgx.Conn, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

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
		{1, "905321110001", "", "Merhaba Değerli müşterimiz, indirim başladı."},
		// No first name.
		{2, "905321110002", "", "Merhaba Değerli müşterimiz, indirim başladı."},
		{4, "905321110004", "", "Merhaba Deniz, indirim başladı."},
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
		{1, "a@example.com", "Ayşe, size özel", "Merhaba Ayşe!"},
		{2, "b@example.com", "Değerli müşterimiz, size özel", "Merhaba Değerli müşterimiz!"},
		{3, "c@example.com", "Can, size özel", "Merhaba Can!"},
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

// A second approval changes nothing and gets the numbers of the first.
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
	if !again.Already || again.Channels[broker.SMS].Sending != 3 || again.Channels[broker.Email].Sending != 3 {
		t.Errorf("the second approval: %+v, want the three rows of each channel and the mark that it was approved before", again)
	}
	if n := count(t, conn, "select count(*) from deliveries where campaign_id = $1", id); n != 6 {
		t.Errorf("the campaign has %d rows after two approvals, want 6", n)
	}
	if n := count(t, conn, "select count(*) from outbox"); n != 6 {
		t.Errorf("the outbox has %d messages after two approvals, want 6", n)
	}
}

// After the approval nothing of the campaign changes any more.
func TestAnApprovedCampaignCannotBeChanged(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	if _, err := campaign.Approve(ctx, conn, id, false, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(elsewhere), both, now); !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("a new rule for an approved campaign: %v", err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "another text"); !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("a new text for an approved campaign: %v", err)
	}
	if n := count(t, conn, "select count(*) from segment_versions where campaign_id = $1", id); n != 1 {
		t.Errorf("the campaign has %d versions of its rule, want the one it was approved with", n)
	}
}

// What an approval refuses, and that it then writes nothing at all.
func TestWhatAnApprovalRefuses(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	wrong := func(err error) bool {
		var invalid *campaign.Invalid
		return errors.As(err, &invalid)
	}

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
	if _, _, err := campaign.SetSegment(ctx, conn, bare, in(here), both, now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, bare, broker.SMS, "", "hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, bare, false, now); !wrong(err) || !strings.Contains(err.Error(), "email") {
		t.Errorf("a campaign without its e-mail text: %v", err)
	}

	// A text belongs to the audience it was written for: a new rule takes
	// the texts of the old one away.
	stale := ready(t, conn)
	var oldSMS, oldMail int64
	if err := conn.QueryRow(ctx, "select current_sms_content_version_id, current_email_content_version_id from campaigns where id = $1", stale).Scan(&oldSMS, &oldMail); err != nil {
		t.Fatal(err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, stale, in(elsewhere), both, now); err != nil {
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

	// A stored rule that the rule language no longer accepts, as after a
	// change of the catalogue: the approval says so, in words.
	gone := ready(t, conn)
	if _, err := conn.Exec(ctx, `update segment_versions set rule = replace(rule::text, $2, 'Atlantis')::jsonb where campaign_id = $1`, gone, here); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, gone, false, now); !wrong(err) || !strings.Contains(err.Error(), "no longer") {
		t.Errorf("a stored rule with a value the catalogue does not have: %v", err)
	}

	// Everybody, without saying so.
	all := ready(t, conn)
	if _, _, err := campaign.SetSegment(ctx, conn, all, segment.Segment{Scope: segment.Everyone}, []string{broker.SMS}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, all, broker.SMS, "", "hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, all, false, now); !errors.Is(err, campaign.ErrEveryone) {
		t.Errorf("every customer, without the word for it: %v", err)
	}

	// Nobody: customer 5 is the only one in the audience, and cannot be
	// written to on either channel.
	nobody := ready(t, conn)
	if _, err := conn.Exec(ctx, "update customers set city = $1 where id <> 5", elsewhere); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.Approve(ctx, conn, nobody, false, now); !errors.Is(err, campaign.ErrEmpty) {
		t.Errorf("a campaign that nobody would get: %v", err)
	}

	if n := count(t, conn, "select (select count(*) from deliveries) + (select count(*) from outbox) + (select count(*) from campaigns where status <> 'draft')"); n != 0 {
		t.Errorf("the refused approvals left %d rows, messages or campaigns that are not drafts", n)
	}

	// With the word for it, every customer who can be written to gets the SMS.
	if _, err := conn.Exec(ctx, "update customers set city = $1", here); err != nil {
		t.Fatal(err)
	}
	approval, err := campaign.Approve(ctx, conn, all, true, now)
	if err != nil || approval.Channels[broker.SMS] != (campaign.Counts{Matched: 6, NoConsent: 1, Duplicate: 1, Sending: 4}) {
		t.Errorf("every customer, with the word for it: %+v, %v", approval, err)
	}
}

// What a rule and a text have to be before the campaign takes them.
func TestWhatADraftRefuses(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	wrong := func(err error) bool {
		var invalid *campaign.Invalid
		return errors.As(err, &invalid)
	}
	if _, err := campaign.Create(ctx, conn, "   "); !wrong(err) {
		t.Errorf("a campaign without a brief: %v", err)
	}
	id, err := campaign.Create(ctx, conn, "a brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "hello"); !wrong(err) {
		t.Errorf("a text before there is an audience: %v", err)
	}
	for what, c := range map[string]struct {
		rule     segment.Segment
		channels []string
	}{
		"a city that is not in the catalogue": {in("Atlantis"), both},
		"no channel":                          {in(here), nil},
		"a channel that is none":              {in(here), []string{"push"}},
		"a channel that is none next to one":  {in(here), []string{broker.SMS, "push"}},
		"a rule without a condition":          {segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All}}, both},
	} {
		if _, _, err := campaign.SetSegment(ctx, conn, id, c.rule, c.channels, now); !wrong(err) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, _, err := campaign.SetSegment(ctx, conn, 999, in(here), both, now); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("a rule for a campaign that does not exist: %v", err)
	}
	version, sentence, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.Email, broker.Email}, now)
	if err != nil || version == 0 || !strings.Contains(sentence, here) {
		t.Fatalf("a rule: version %d, %q, %v", version, sentence, err)
	}
	// A channel that was named twice is one channel.
	if n := count(t, conn, "select cardinality(channels) from segment_versions where id = $1", version); n != 1 {
		t.Errorf("the rule has %d channels for e-mail named twice", n)
	}
	for what, c := range map[string]struct{ channel, subject, body string }{
		"a channel the campaign does not use": {broker.SMS, "", "hello"},
		"an e-mail without a subject":         {broker.Email, "", "hello"},
		"an empty text":                       {broker.Email, "Offer", "  "},
		"a channel that is none":              {"push", "", "hello"},
	} {
		if _, err := campaign.SetContent(ctx, conn, id, c.channel, c.subject, c.body); !wrong(err) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.SMS}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "Offer", "hello"); !wrong(err) {
		t.Errorf("an SMS with a subject: %v", err)
	}
	if n := count(t, conn, "select count(*) from content_versions"); n != 0 {
		t.Errorf("%d texts were written, all of them refused", n)
	}
	if _, err := campaign.Read(ctx, conn, 999, now); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("reading a campaign that does not exist: %v", err)
	}
}
