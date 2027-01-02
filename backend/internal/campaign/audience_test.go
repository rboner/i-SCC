package campaign_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// From a brief with a phrase that cannot be a condition to an approval: the
// phrase stops the campaign until a person goes on without it.
func TestAPhraseStopsTheCampaignUntilSomebodyDecides(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	r := halfKnown(t)
	reading := readBrief(t, conn, r, id)
	if reading.Outcome != audience.NeedsDecision || reading.Version == 0 || !reading.Current || reading.Stored {
		t.Fatalf("the reading: %+v", reading)
	}
	if r.limit <= 0 || r.limit > campaign.MaxReading {
		t.Errorf("the model was given %v to answer, want three minutes at most", r.limit)
	}
	if len(reading.Phrases) != 3 || reading.Phrases[0].Open || !reading.Phrases[1].Open || reading.Phrases[2].Open || reading.Offer.Discount != "%10" || !strings.Contains(reading.Rule, here) {
		t.Errorf("the reading: %+v", reading.View)
	}
	texts(t, conn, id)
	if _, err := approve(ctx, conn, id, false, now); !strings.Contains(problem(err), "podcast dinleyen müşterilere") {
		t.Errorf("an approval with an open phrase: %v, want a word about the phrase", err)
	}

	// What can not be decided about, and who looks at an old version.
	for what, try := range map[string]struct {
		version int64
		index   int
		moved   bool
	}{
		"a phrase that is mapped": {reading.Version, 0, false},
		"an offer":                {reading.Version, 2, false},
		"a phrase that is none":   {reading.Version, 3, false},
		"a phrase before all":     {reading.Version, -1, false},
		"another version":         {reading.Version + 1, 1, true},
	} {
		_, _, err := campaign.DropPhrase(ctx, conn, id, try.version, try.index, now)
		if errors.Is(err, campaign.ErrMoved) != try.moved || !try.moved && problem(err) == "" {
			t.Errorf("%s: %v", what, err)
		}
	}
	version, view, err := campaign.DropPhrase(ctx, conn, id, reading.Version, 1, now)
	if err != nil || version == reading.Version || view.Phrases[1].Open || view.Phrases[1].Resolution != audience.Dropped {
		t.Fatalf("without the phrase: %d, %+v, %v", version, view, err)
	}
	// The rule is the same, so the texts are still the campaign's.
	approval, err := approve(ctx, conn, id, false, now)
	if err != nil || approval.Channels[broker.SMS].Matched != 5 {
		t.Fatalf("the approval: %+v, %v", approval, err)
	}
	if _, _, err := campaign.DropPhrase(ctx, conn, id, version, 1, now); !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("a decision after the approval: %v", err)
	}
	status, err := campaign.Read(ctx, conn, id, now)
	if err != nil || status.Version != version || status.Audience == nil || len(status.Audience.Phrases) != 3 || status.Audience.Phrases[1].Resolution != audience.Dropped {
		t.Errorf("the campaign afterwards: %+v, %v", status, err)
	}
}

// Without the only phrase about the audience nothing is left to filter by.
// That is every customer, and it needs the word for every customer.
func TestWithoutItsLastPhraseTheAudienceIsEveryone(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	reading := readBrief(t, conn, answering(t, "filtered", nil, phrase("podcast dinleyen müşterilere", "audience", "unclear")), id)
	if reading.Outcome != audience.NeedsDecision || reading.Rule != "" {
		t.Fatalf("the reading: %+v", reading)
	}
	if _, err := approve(ctx, conn, id, true, now); problem(err) == "" {
		t.Errorf("an approval before the decision, with the word for everyone: %v", err)
	}
	_, view, err := campaign.DropPhrase(ctx, conn, id, reading.Version, 0, now)
	if err != nil || view.Segment.Scope != segment.Everyone {
		t.Fatalf("without the phrase: %+v, %v", view, err)
	}
	texts(t, conn, id)
	if _, err := approve(ctx, conn, id, false, now); !errors.Is(err, campaign.ErrEveryone) {
		t.Errorf("the approval without the word for everyone: %v", err)
	}
	if _, err := approve(ctx, conn, id, true, now); err != nil {
		t.Errorf("the approval with it: %v", err)
	}
}

// A brief that names nobody has no rule. A person can still say who it is
// for, and the brief alone never means everyone.
func TestABriefThatNamesNobody(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	reading := readBrief(t, conn, answering(t, "filtered", nil, phrase("%10 indirim", "offer", "mapped")), id)
	if reading.Outcome != audience.NoAudience || reading.Rule != "" {
		t.Fatalf("the reading: %+v", reading)
	}
	if _, err := approve(ctx, conn, id, true, now); !strings.Contains(problem(err), "no audience") {
		t.Errorf("an approval of nobody: %v", err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, nil, now); err != nil {
		t.Fatal(err)
	}
	texts(t, conn, id)
	if _, err := approve(ctx, conn, id, false, now); err != nil {
		t.Errorf("an approval of what a person chose: %v", err)
	}
}

// What a person changes about the rule keeps what the brief said: an open
// phrase stays open, a phrase whose condition is gone is open again, and the
// offer and the warnings go along.
func TestAnEditKeepsWhatTheBriefSaid(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	r := halfKnown(t)
	readBrief(t, conn, r, id)
	texts(t, conn, id)
	look := func() campaign.Status {
		t.Helper()
		status, err := campaign.Read(ctx, conn, id, now)
		if err != nil {
			t.Fatal(err)
		}
		return status
	}
	openOnes := func() []string {
		var out []string
		for _, p := range look().Audience.Phrases {
			if p.Open {
				out = append(out, p.Text)
			}
		}
		return out
	}
	hasTexts := func() bool {
		return count(t, conn, "select count(*) from campaigns where id = $1 and current_sms_content_version_id is not null", id) == 1
	}

	// One channel less: the same rule and the same offer.
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.SMS}, nil, now); err != nil {
		t.Fatal(err)
	}
	if got := openOnes(); !slices.Equal(got, []string{"podcast dinleyen müşterilere"}) || look().Audience.Offer.Discount != "%10" || !hasTexts() {
		t.Errorf("after a channel was switched off: open %q, %+v, texts %v", got, look().Audience.Offer, hasTexts())
	}
	// Another offer: the rule stays, and so do the texts, which are stale now.
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, &audience.Offer{Discount: "%20"}, now); err != nil {
		t.Fatal(err)
	}
	if look().Audience.Offer.Discount != "%20" || !hasTexts() || !look().Texts[broker.SMS].Current.Stale {
		t.Errorf("after another offer: %+v, texts %v", look().Audience.Offer, hasTexts())
	}
	// Another city is the same condition, corrected.
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(elsewhere), both, nil, now); err != nil {
		t.Fatal(err)
	}
	if got := openOnes(); !slices.Equal(got, []string{"podcast dinleyen müşterilere"}) {
		t.Errorf("after another city: open %q", got)
	}
	// Another condition in the place of the one the phrase asked for, also
	// when it was given the same id.
	age := int64(30)
	other := segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
		{ID: "c1", Type: segment.Number, Field: segment.Age, Operator: segment.AtLeast, Value: &age},
	}}}
	if _, _, err := campaign.SetSegment(ctx, conn, id, other, both, nil, now); err != nil {
		t.Fatal(err)
	}
	if got := openOnes(); !slices.Equal(got, []string{"Oradaki", "podcast dinleyen müşterilere"}) {
		t.Errorf("after the condition of a phrase was taken out: open %q", got)
	}
	if n := count(t, conn, "select count(*) from segment_versions where campaign_id = $1 and origin = 'human' and model is null", id); n != 4 {
		t.Errorf("%d versions are a person's, want 4", n)
	}
	// The same edit once more. The rule has no condition under the id any
	// more, and the phrase still names it.
	if _, _, err := campaign.SetSegment(ctx, conn, id, other, both, nil, now); err != nil {
		t.Fatal(err)
	}
	if got := openOnes(); !slices.Equal(got, []string{"Oradaki", "podcast dinleyen müşterilere"}) {
		t.Errorf("the same edit again: open %q", got)
	}
}

// The offer is for the gold members, and a person gives the rule another tier by
// hand. Nobody else is sent an offer for gold members without having said so.
func TestAnEditAsksAboutTheOffer(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	tiers := func(values ...string) segment.Segment {
		return segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
			{ID: "c1", Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.In, Values: values}}}}
	}
	id := draftWith(t, conn, "Gold üyelere yazalım. Gold üyelere %10 indirim")
	readBrief(t, conn, answering(t, "filtered", tiers("gold").Rule, phrase("Gold üyelere yazalım", "audience", "mapped", "c1"), phrase("Gold üyelere %10 indirim", "offer", "mapped")), id)
	for _, edit := range []struct {
		values []string
		asked  bool
	}{{[]string{"gold"}, false}, {[]string{"silver"}, true}, {[]string{"gold", "silver"}, true}, {[]string{"gold"}, false}} {
		if _, _, err := campaign.SetSegment(ctx, conn, id, tiers(edit.values...), both, nil, now); err != nil {
			t.Fatal(err)
		}
		texts(t, conn, id)
		_, err := campaign.OpenReview(ctx, conn, id, 0, true, now)
		if asked := strings.Contains(problem(err), "Gold üyelere %10 indirim"); asked != edit.asked {
			t.Errorf("a rule for %q: %v, want the offer to be asked about: %v", edit.values, err, edit.asked)
		}
	}
}

// The same edit is sent again and again, with an id that a phrase names, and
// at last with one channel less. The rule is the same each time, so the
// texts stay. The test is the Go reviewer's.
func TestTheSameEditKeepsTheTexts(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	readBrief(t, conn, halfKnown(t), id)
	age := int64(30)
	edit := segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
		{ID: "c1", Type: segment.Number, Field: segment.Age, Operator: segment.AtLeast, Value: &age},
	}}}
	put := func(channels []string) {
		t.Helper()
		if _, _, err := campaign.SetSegment(ctx, conn, id, edit, channels, nil, now); err != nil {
			t.Fatal(err)
		}
	}
	put(both)
	put(both)
	texts(t, conn, id)
	put([]string{broker.SMS})
	if c := look(t, conn, id, now).Texts[broker.SMS].Current; c == nil || c.Stale {
		t.Errorf("only a channel changed, and the SMS text is %+v, want one for this rule", c)
	}
}

// A person sends the same edit twice, the second time with one channel less. The
// condition took the place of the one that a phrase asked for, so the phrase waits
// for a decision both times, and the texts of the rule are still its texts.
func TestTheSameEditAgain(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	readBrief(t, conn, halfKnown(t), id)
	age := int64(30)
	older := segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: []segment.Condition{
		{ID: "c1", Type: segment.Number, Field: segment.Age, Operator: segment.AtLeast, Value: &age},
	}}}
	edit := func(s segment.Segment, channels ...string) (open []string) {
		t.Helper()
		if _, _, err := campaign.SetSegment(ctx, conn, id, s, channels, nil, now); err != nil {
			t.Fatal(err)
		}
		status, err := campaign.Read(ctx, conn, id, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range status.Audience.Phrases {
			if p.Open {
				open = append(open, p.Text)
			}
		}
		return open
	}
	want := []string{"Oradaki", "podcast dinleyen müşterilere"}
	if got := edit(older, both...); !slices.Equal(got, want) {
		t.Fatalf("after the edit: open %q, want %q", got, want)
	}
	texts(t, conn, id)
	if got := edit(older, broker.SMS); !slices.Equal(got, want) {
		t.Errorf("after the same edit again: open %q, want %q", got, want)
	}
	if count(t, conn, "select count(*) from campaigns where id = $1 and current_sms_content_version_id is not null", id) != 1 {
		t.Error("the same rule came again, and its text is gone")
	}
	// Everybody in between: the phrase still names a condition that is gone.
	edit(segment.Segment{Scope: segment.Everyone}, both...)
	if got := edit(older, both...); !slices.Equal(got, want) {
		t.Errorf("after everybody and the same edit: open %q, want %q", got, want)
	}
}

// The warnings of a reading are stored with it, and an edit by hand takes the
// ones along that are still true.
func TestTheWarningsGoAlong(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief+", pazartesi sabahı")
	rule := in(here)
	rule.Rule.Conditions = append(rule.Rule.Conditions, segment.Condition{ID: "c2", Type: segment.Event, Event: segment.Visit, Operator: segment.Happened})
	reading := readBrief(t, conn, answering(t, "filtered", rule.Rule, phrase("Oradaki", "audience", "mapped", "c1", "c2"),
		phrase("podcast dinleyen müşterilere", "audience", "unsupported"), phrase("%10 indirim", "offer", "mapped")), id)
	kinds := func(warnings []audience.Warning) string {
		var out []string
		for _, w := range warnings {
			out = append(out, w.Kind+" "+w.Value)
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	if got := kinds(reading.Warnings); got != "assumed_window 30, unused_text pazartesi sabahı" {
		t.Fatalf("the warnings of the reading: %s", got)
	}
	look := func() string {
		t.Helper()
		status, err := campaign.Read(ctx, conn, id, now)
		if err != nil {
			t.Fatal(err)
		}
		return kinds(status.Audience.Warnings)
	}
	if got := look(); got != "assumed_window 30, unused_text pazartesi sabahı" {
		t.Errorf("the warnings of the campaign: %s", got)
	}
	// The condition with the assumed window goes, and its warning with it.
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, nil, now); err != nil {
		t.Fatal(err)
	}
	if got := look(); got != "unused_text pazartesi sabahı" {
		t.Errorf("the warnings after the edit: %s", got)
	}
}

// The model left the discount out and made up a last day. Both stay told when a
// channel is switched off, and each goes when somebody puts it right.
func TestWhatIsWrongWithTheOfferStaysTold(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	r := halfKnown(t)
	r.answer.Text = strings.NewReplacer(`"ends":null`, `"ends":"31 Aralık"`, `"discount":"%10"`, `"discount":null`).Replace(r.answer.Text)
	readBrief(t, conn, r, id)
	for _, c := range []struct {
		offer    *audience.Offer
		channels []string
		want     string
	}{
		{nil, []string{broker.SMS}, "offer_missing %10, offer_invented 31 Aralık"},
		{&audience.Offer{}, []string{broker.SMS}, "offer_missing %10"},
		{&audience.Offer{Discount: "%10"}, both, ""},
	} {
		if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), c.channels, c.offer, now); err != nil {
			t.Fatal(err)
		}
		status, err := campaign.Read(ctx, conn, id, now)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, w := range status.Audience.Warnings {
			if w.Kind == audience.OfferMissing || w.Kind == audience.OfferInvented {
				got = append(got, w.Kind+" "+w.Value)
			}
		}
		if strings.Join(got, ", ") != c.want {
			t.Errorf("with the offer %+v: %q is told, want %q", c.offer, got, c.want)
		}
	}
}

// Two phrases are open and there is no rule yet. A decision about one of them
// changes neither the rule nor the offer, and a text that was written stays.
func TestADecisionKeepsTheTextsWithoutARule(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	reading := readBrief(t, conn, answering(t, "filtered", nil, phrase("Oradaki", "audience", "unsupported"),
		phrase("podcast dinleyen müşterilere", "audience", "unsupported"), phrase("%10 indirim", "offer", "mapped")), id)
	texts(t, conn, id)
	if _, _, err := campaign.DropPhrase(ctx, conn, id, reading.Version, 0, now); err != nil {
		t.Fatal(err)
	}
	if count(t, conn, "select count(*) from campaigns where id = $1 and current_sms_content_version_id is not null", id) != 1 {
		t.Error("one of two open phrases was decided about, and the text is gone")
	}
}

// A draft from before has an offer without fields. The migration writes them,
// so the same offer is the same one afterwards.
func TestAnOfferFromBeforeIsTheSameOffer(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	if _, err := conn.Exec(ctx, "update segment_versions set offer = '{}'"); err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../store/migrations/0004_an_offer_has_its_three_fields.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.SMS}, nil, now); err != nil {
		t.Fatal(err)
	}
	if r := review(t, conn, id); len(r.ToAccept) != 0 {
		t.Errorf("the texts of a draft from before: %+v", r.ToAccept)
	}
}
