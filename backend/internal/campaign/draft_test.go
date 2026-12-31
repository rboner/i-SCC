package campaign_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

func TestWhatIsNoBrief(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := campaign.Create(ctx, conn, "   "); !wrong(err) {
		t.Errorf("a campaign without a brief: %v", err)
	}
	// PostgreSQL takes no NUL: that is the caller's mistake, not a fault of the server.
	if _, err := campaign.Create(ctx, conn, "a\x00b"); !wrong(err) {
		t.Errorf("a brief with a NUL: %v", err)
	}
	// Letters are counted and not bytes, and the space around them is not.
	most := strings.Repeat("ş", campaign.MaxBrief)
	id, err := campaign.Create(ctx, conn, "  "+most+"\n")
	if err != nil {
		t.Fatalf("the longest brief: %v", err)
	}
	if _, err := campaign.Create(ctx, conn, most+"ş"); !wrong(err) || !strings.Contains(problem(err), "2001 characters") {
		t.Errorf("a brief that is too long: %v", err)
	}
	if err := campaign.SetBrief(ctx, conn, id, most+"ş"); !wrong(err) {
		t.Errorf("another brief that is too long: %v", err)
	}
}

func TestWhatIsNoAudience(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id, err := campaign.Create(ctx, conn, "a brief")
	if err != nil {
		t.Fatal(err)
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
		"a condition whose id holds a NUL": {segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
			{ID: "c\x00", Type: "attribute", Field: catalog.City, Operator: segment.In, Values: []string{here}},
		}}}, both},
	} {
		if _, _, err := campaign.SetSegment(ctx, conn, id, c.rule, c.channels, nil, now); !wrong(err) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, _, err := campaign.SetSegment(ctx, conn, 999, in(here), both, nil, now); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("a rule for a campaign that does not exist: %v", err)
	}
	if _, err := campaign.Read(ctx, conn, 999, now); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("reading a campaign that does not exist: %v", err)
	}
}

func TestTheAudienceOfADraft(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id, err := campaign.Create(ctx, conn, "a brief")
	if err != nil {
		t.Fatal(err)
	}
	version, sentence, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.Email, broker.Email}, nil, now)
	if err != nil || version == 0 || !strings.Contains(sentence, here) {
		t.Fatalf("a rule: version %d, %q, %v", version, sentence, err)
	}
	// An id may hold a backslash and the letters that follow it: that is
	// text, and no NUL.
	literal := in(here)
	literal.Rule.Conditions[0].ID = `c\u0000`
	if _, _, err := campaign.SetSegment(ctx, conn, id, literal, []string{broker.Email}, nil, now); err != nil {
		t.Errorf("a condition whose id is a backslash and five more characters: %v", err)
	}
	// A channel that was named twice is one channel.
	if n := count(t, conn, "select cardinality(channels) from segment_versions where id = $1", version); n != 1 {
		t.Errorf("the rule has %d channels for e-mail named twice", n)
	}
}

func TestWhatIsNoText(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id, err := campaign.Create(ctx, conn, "a brief")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "hello", now); !wrong(err) {
		t.Errorf("a text before there is an audience: %v", err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.Email}, nil, now); err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]struct{ channel, subject, body string }{
		"a channel the campaign does not use": {broker.SMS, "", "hello"},
		"an e-mail without a subject":         {broker.Email, "", "hello"},
		"an empty text":                       {broker.Email, "Offer", "  "},
		"a text with a NUL":                   {broker.Email, "Offer", "hel\x00lo"},
		"a subject with a NUL":                {broker.Email, "Of\x00fer", "hello"},
		"a channel that is none":              {"push", "", "hello"},
	} {
		if _, err := campaign.SetContent(ctx, conn, id, c.channel, c.subject, c.body, now); !wrong(err) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.SMS}, nil, now); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "Offer", "hello", now); !wrong(err) {
		t.Errorf("an SMS with a subject: %v", err)
	}
	if n := count(t, conn, "select count(*) from content_versions"); n != 0 {
		t.Errorf("%d texts were written, all of them refused", n)
	}
}

// Switching a channel off, or on again, is no new rule: the texts stay the
// campaign's, and it can be approved without writing them again.
func TestSwitchingAChannelKeepsTheTexts(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.SMS}, nil, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, nil, now); err != nil {
		t.Fatal(err)
	}
	if n := count(t, conn, "select count(*) from segment_versions where campaign_id = $1", id); n != 3 {
		t.Errorf("the campaign has %d versions of its rule, want one for each change of its channels", n)
	}
	approval, err := approve(ctx, conn, id, false, now)
	if err != nil || approval.Channels[broker.SMS].Sending != 3 || approval.Channels[broker.Email].Sending != 3 {
		t.Fatalf("a campaign whose channel was switched off and on: %+v, %v, want three messages on each channel", approval, err)
	}
	if got := rows(t, conn, id, broker.Email); len(got) != 3 || got[0].subject != "Ayşe, size özel" {
		t.Errorf("the e-mail rows: %+v, want the text that was written before the channel was switched off", got)
	}

	// A channel that is off gets nothing, although its text is still there.
	off := ready(t, conn)
	if _, _, err := campaign.SetSegment(ctx, conn, off, in(here), []string{broker.Email}, nil, now); err != nil {
		t.Fatal(err)
	}
	approval, err = approve(ctx, conn, off, false, now)
	if err != nil || len(approval.Channels) != 1 || approval.Channels[broker.Email].Sending != 3 {
		t.Fatalf("a campaign whose SMS was switched off: %+v, %v, want three e-mails and nothing else", approval, err)
	}
	if n := count(t, conn, "select count(*) from deliveries where campaign_id = $1 and channel = 'sms'", off); n != 0 {
		t.Errorf("%d SMS rows were written for a campaign that does not go out by SMS", n)
	}
}

// After the approval nothing of the campaign changes any more.
func TestAnApprovedCampaignCannotBeChanged(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	if _, err := approve(ctx, conn, id, false, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(elsewhere), both, nil, now); !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("a new rule for an approved campaign: %v", err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "another text", now); !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("a new text for an approved campaign: %v", err)
	}
	if n := count(t, conn, "select count(*) from segment_versions where campaign_id = $1", id); n != 1 {
		t.Errorf("the campaign has %d versions of its rule, want the one it was approved with", n)
	}
}
