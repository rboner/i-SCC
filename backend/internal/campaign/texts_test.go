package campaign_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/content"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// A text from the start of its writing to the message: the row says that it
// is being written, then that it is ready, and it is the campaign's.
func TestATextIsWrittenAndSent(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := withAudience(t, conn)
	sms := start(t, conn, id, broker.SMS)
	if last := look(t, conn, id, now).Texts[broker.SMS]; last.Current != nil || last.Last == nil || last.Last.Status != campaign.Generating {
		t.Errorf("while it is written: %+v", last)
	}
	if _, err := campaign.StartWriting(ctx, conn, id, broker.SMS, now); !errors.Is(err, campaign.ErrWriting) {
		t.Errorf("a second text for the channel: %v", err)
	}
	mail := start(t, conn, id, broker.Email) // the other channel is free

	body := "Merhaba {{first_name}}, %10 indirim sizi bekliyor."
	r := writing(t, map[string]string{"body": body})
	written, err := sms.Finish(ctx, conn, author(r), quietly)
	if err != nil || written.Outcome != writer.Ready || !written.Current || written.Body != body || len(written.Warnings) != 0 || written.Parts != 2 {
		t.Fatalf("the SMS: %+v, %v", written, err)
	}
	// Two parts: the ğ and the ş of the greeting are not in the alphabet of GSM.
	if r.limit <= 0 || r.limit > campaign.MaxWriting {
		t.Errorf("the model was given %v", r.limit)
	}
	if letter, err := mail.Finish(ctx, conn, author(writing(t, map[string]string{"subject": "Size özel", "body": "Merhaba!"})), quietly); err != nil || len(letter.Warnings) != 1 || letter.Warnings[0].Code != content.OfferLeft || letter.Parts != 0 {
		t.Fatalf("the e-mail: %+v, %v", letter, err)
	}
	status := look(t, conn, id, now)
	text, letter := status.Texts[broker.SMS], status.Texts[broker.Email]
	if text.Current == nil || text.Last != nil || text.Current.Body != body || text.Current.Origin != "model" || text.Current.Version != written.Version || text.Current.Parts != 2 || text.Current.Problems == nil {
		t.Errorf("the SMS of the campaign: %+v", text)
	}
	// The e-mail says nothing of the offer: a person is told, and it can be sent.
	if letter.Current == nil || len(letter.Current.Warnings) != 1 || letter.Current.Warnings[0].Code != content.OfferLeft {
		t.Errorf("the e-mail of the campaign: %+v", letter.Current)
	}
	if _, err := approve(ctx, conn, id, false, now); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, conn, id, broker.SMS); len(got) != 3 || got[2].body != "Merhaba Deniz, %10 indirim sizi bekliyor."+content.OptOut {
		t.Errorf("the messages: %+v", got)
	}
	if n := count(t, conn, "select count(*) from llm_calls where model = 'a-writer' and step in ('sms', 'email') and prompt_version = $1", writer.PromptVersion()); n != 2 {
		t.Errorf("%d calls are written down, want 2", n)
	}
	if _, err := campaign.StartWriting(ctx, conn, id, broker.SMS, now); !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("a text for an approved campaign: %v", err)
	}
}

// What a text needs before it can be written.
func TestWhenNoTextIsWritten(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	bare := draftWith(t, conn, brief)
	open := draftWith(t, conn, brief)
	readBrief(t, conn, halfKnown(t), open)
	one := withAudience(t, conn)
	if _, _, err := campaign.SetSegment(ctx, conn, one, in(here), []string{broker.Email}, nil, now); err != nil {
		t.Fatal(err)
	}
	none := draftWith(t, conn, brief+" .")
	readBrief(t, conn, answering(t, "filtered", nil, phrase("%10 indirim", "offer", "mapped")), none)
	for what, c := range map[string]struct {
		id            int64
		channel, says string
	}{
		"no audience":               {bare, broker.SMS, "no audience"},
		"a brief that names nobody": {none, broker.SMS, "no audience"},
		"an open phrase":            {open, broker.SMS, "podcast"},
		"a channel that is off":     {one, broker.SMS, "does not go out by sms"},
		"a channel that is none":    {one, "push", "not a channel"},
	} {
		if _, err := campaign.StartWriting(ctx, conn, c.id, c.channel, now); !strings.Contains(problem(err), c.says) {
			t.Errorf("%s: %v, want a word about %q", what, err, c.says)
		}
	}
	if _, err := campaign.StartWriting(ctx, conn, 999, broker.SMS, now); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("a campaign that does not exist: %v", err)
	}
	if n := count(t, conn, "select count(*) from content_versions"); n != 0 {
		t.Errorf("%d rows were opened for nothing", n)
	}
}

// The model is told the words of the brief about the offer and the tone, and
// how long the longest name is. It is told no name.
func TestWhatTheWriterIsTold(t *testing.T) {
	conn := open(t)
	id := draftWith(t, conn, brief+" samimi bir dille")
	reading := readBrief(t, conn, answering(t, "filtered", in(here).Rule, phrase("Oradaki", "audience", "mapped", "c1"),
		phrase("%10 indirim", "offer", "mapped"), phrase("samimi bir dille", "tone", "mapped")), id)
	if reading.Outcome != audience.Ready {
		t.Fatalf("%+v", reading)
	}
	if _, err := conn.Exec(context.Background(), "update customers set first_name = 'Muhammed Abdurrahman Can' where id = 4"); err != nil {
		t.Fatal(err)
	}
	var told string
	model := modelFunc(func(_ context.Context, r llm.Request) (llm.Answer, error) {
		told = r.User
		return llm.Answer{Text: `{"body":"Merhaba"}`, StopReason: llm.EndTurn}, nil
	})
	if _, err := start(t, conn, id, broker.SMS).Finish(context.Background(), conn, campaign.Author{Model: model, Config: writer.DefaultConfig(), As: "x"}, quietly); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{here, "indirim: %10", "samimi bir dille", "counts as 24 letters"} {
		if !strings.Contains(told, want) {
			t.Errorf("the writer was not told %q: %s", want, told)
		}
	}
	if strings.Contains(told, "Muhammed") || strings.Contains(told, "podcast") {
		t.Errorf("the writer was told more: %s", told)
	}
}

// A text of a person passes the same rules, for the people of this audience.
func TestATextOfAPersonPassesTheSameRules(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := withAudience(t, conn)
	for what, body := range map[string]string{"a link": "www.ornek.com", "another variable": "{{city}}", "too long": strings.Repeat("a", 161)} {
		if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", body, now); problem(err) == "" {
			t.Errorf("%s: %v", what, err)
		}
	}
	// It fits the neutral greeting, and not the longest name of the audience.
	tight := strings.Repeat("a", content.Budget(broker.SMS)-20) + content.FirstName
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", tight, now); err != nil {
		t.Fatalf("a text that fits: %v", err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.Email, "Konu", "Merhaba", now); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "update customers set first_name = $1 where id = 4", strings.Repeat("Ü", 30)); err != nil {
		t.Fatal(err)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", tight, now); !strings.Contains(problem(err), "1 alıcıda") {
		t.Errorf("a text that is too long for one: %v", err)
	}
	// The name came after the text was written: the approval measures again.
	if _, err := approve(ctx, conn, id, false, now); !strings.Contains(problem(err), "1 alıcıda") {
		t.Errorf("an approval of it: %v", err)
	}
	if n := count(t, conn, "select count(*) from deliveries"); n != 0 {
		t.Errorf("the refused approval wrote %d rows", n)
	}
	// Somebody with a long name who gets no SMS does not count.
	if _, err := conn.Exec(ctx, "update channel_consents set allowed = false where address = '905321110004'"); err != nil {
		t.Fatal(err)
	}
	if _, err := approve(ctx, conn, id, false, now); err != nil {
		t.Errorf("without the one: %v", err)
	}
}

// Everyone is an audience too.
func TestATextForEveryone(t *testing.T) {
	conn := open(t)
	id := draftWith(t, conn, brief)
	if _, _, err := campaign.SetSegment(context.Background(), conn, id, segment.Segment{Scope: segment.Everyone}, both, nil, now); err != nil {
		t.Fatal(err)
	}
	written, err := start(t, conn, id, broker.SMS).Finish(context.Background(), conn, author(writing(t, map[string]string{"body": "Merhaba"})), quietly)
	if err != nil || !written.Current {
		t.Errorf("%+v, %v", written, err)
	}
}

// An SMS costs what the longest one of its recipients costs, and that is said
// of a text of the model and of a person, also when it is read later.
func TestWhatAnSMSIsChargedAs(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := withAudience(t, conn)
	if _, err := conn.Exec(ctx, "update customers set first_name = $1 where id = 4", strings.Repeat("ş", 30)); err != nil {
		t.Fatal(err)
	}
	// 130 letters with the neutral name are two parts, and 142 are three.
	body := strings.Repeat("a", 87) + " " + content.FirstName
	written, err := start(t, conn, id, broker.SMS).Finish(ctx, conn, author(writing(t, map[string]string{"body": body})), quietly)
	if err != nil || !written.Current || written.Parts != 3 {
		t.Errorf("of the model: %+v, %v", written, err)
	}
	if got := look(t, conn, id, now).Texts[broker.SMS].Current; got == nil || got.Parts != 3 {
		t.Errorf("of the model, read later: %+v", got)
	}
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", body, now); err != nil {
		t.Fatal(err)
	}
	if got := look(t, conn, id, now).Texts[broker.SMS].Current; got == nil || got.Origin != "human" || got.Parts != 3 {
		t.Errorf("of a person: %+v", got)
	}
}
