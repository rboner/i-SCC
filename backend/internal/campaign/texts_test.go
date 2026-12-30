package campaign_test

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/rboner/i-SCC/backend/internal/writer"
)

func author(r *reader) campaign.Author {
	return campaign.Author{Model: r, Config: writer.DefaultConfig(), As: "a-writer"}
}

func writing(t *testing.T, fields map[string]string) *reader {
	t.Helper()
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return &reader{answer: llm.Answer{Text: string(encoded), StopReason: llm.EndTurn}}
}

// withAudience makes a draft for the customers of the first city, by both
// channels, with an offer.
func withAudience(t *testing.T, conn *pgx.Conn) int64 {
	t.Helper()
	id := draftWith(t, conn, brief)
	if _, _, err := campaign.SetSegment(context.Background(), conn, id, in(here), both, &audience.Offer{Discount: "%10 indirim"}, now); err != nil {
		t.Fatal(err)
	}
	return id
}

func start(t *testing.T, conn *pgx.Conn, id int64, channel string) *campaign.Writing {
	t.Helper()
	w, err := campaign.StartWriting(context.Background(), conn, id, channel, now)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func quietly(writer.Event) {}

func look(t *testing.T, conn *pgx.Conn, id int64, at time.Time) campaign.Status {
	t.Helper()
	status, err := campaign.Read(context.Background(), conn, id, at)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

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

type modelFunc func(context.Context, llm.Request) (llm.Answer, error)

func (f modelFunc) Ask(ctx context.Context, r llm.Request) (llm.Answer, error) { return f(ctx, r) }

// A text that comes late does not take the place of what happened since it
// was asked for.
func TestALateTextDoesNotTakeThePlaceOfAPerson(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	late := writing(t, map[string]string{"body": "geç kalan metin"})
	for what, meanwhile := range map[string]func(id int64) error{
		"a text of a person": func(id int64) error {
			_, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "benim metnim", now)
			return err
		},
		"another rule": func(id int64) error {
			_, _, err := campaign.SetSegment(ctx, conn, id, in(elsewhere), both, nil, now)
			return err
		},
		"another offer": func(id int64) error {
			_, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, &audience.Offer{Discount: "%50"}, now)
			return err
		},
		"another brief": func(id int64) error { return campaign.SetBrief(ctx, conn, id, "another brief") },
		// The words about the tone and the product came from the old one.
		"another brief with the same rule": func(id int64) error {
			if err := campaign.SetBrief(ctx, conn, id, "another brief"); err != nil {
				return err
			}
			_, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, &audience.Offer{Discount: "%10 indirim"}, now)
			return err
		},
	} {
		id := withAudience(t, conn)
		w := start(t, conn, id, broker.SMS)
		if err := meanwhile(id); err != nil {
			t.Fatal(err)
		}
		written, err := w.Finish(ctx, conn, author(late), quietly)
		if err != nil || written.Current || written.Outcome != writer.Ready {
			t.Errorf("%s: %+v, %v; want a text that is not current", what, written, err)
		}
		if c := look(t, conn, id, now).Texts[broker.SMS]; c.Current != nil && c.Current.Body != "benim metnim" || c.Last == nil && what != "a text of a person" {
			t.Errorf("%s: the campaign has %+v", what, c)
		}
	}
	// Only a channel was switched: the text is for this audience.
	id := withAudience(t, conn)
	w := start(t, conn, id, broker.SMS)
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), []string{broker.SMS}, nil, now); err != nil {
		t.Fatal(err)
	}
	if written, err := w.Finish(ctx, conn, author(late), quietly); err != nil || !written.Current {
		t.Errorf("a channel was switched off meanwhile: %+v, %v", written, err)
	}
}

// A text that cannot be sent is kept with its problems, for a person to
// correct, and the campaign keeps the text it had. So it is when nothing
// comes at all.
func TestATextThatFails(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := withAudience(t, conn)
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "eski metin", now); err != nil {
		t.Fatal(err)
	}
	written, err := start(t, conn, id, broker.SMS).Finish(ctx, conn, author(writing(t, map[string]string{"body": "www.ornek.com"})), quietly)
	if err != nil || written.Outcome != writer.Faulty || written.Current || len(written.Problems) != 1 {
		t.Errorf("a text with a link: %+v, %v", written, err)
	}
	texts := look(t, conn, id, now).Texts[broker.SMS]
	if texts.Current == nil || texts.Current.Body != "eski metin" || texts.Last == nil || texts.Last.Status != campaign.TextFailed || texts.Last.Body != "www.ornek.com" || len(texts.Last.Problems) != 1 {
		t.Errorf("the texts afterwards: %+v, %+v", texts.Current, texts.Last)
	}

	var noAnswer *campaign.NoAnswer
	written, err = start(t, conn, id, broker.SMS).Finish(ctx, conn, author(&reader{err: errors.New("gone")}), quietly)
	if !errors.As(err, &noAnswer) || written.Outcome != writer.Failed {
		t.Errorf("no answer: %+v, %v", written, err)
	}
	written, err = start(t, conn, id, broker.SMS).Finish(ctx, conn, author(&reader{answer: llm.Answer{StopReason: llm.Refusal, Refused: "cyber"}}), quietly)
	if err != nil || written.Outcome != writer.Refused || written.Refused != "cyber" {
		t.Errorf("a refusal: %+v, %v", written, err)
	}
	if n := count(t, conn, "select count(*) from content_versions where status = 'generating'"); n != 0 {
		t.Errorf("%d rows still say that they are being written", n)
	}
}

// The caller goes away in the middle: the row is closed all the same.
func TestARowIsClosedWhenItsCallerHasGone(t *testing.T) {
	conn, pool := openPool(t)
	id := withAudience(t, conn)
	w := start(t, conn, id, broker.SMS)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := writing(t, map[string]string{"body": "Merhaba"})
	r.err = context.Canceled
	r.first = cancel
	if _, err := w.Finish(ctx, pool, author(r), quietly); err == nil {
		t.Error("a caller that has gone got a text")
	}
	if last := look(t, conn, id, now).Texts[broker.SMS].Last; last == nil || last.Status != campaign.TextFailed {
		t.Errorf("the row: %+v", last)
	}
}

// A row whose process is gone says for two minutes that a text is on its
// way, and then no more. Another text can be asked for then, and the API
// closes what is left when it starts.
func TestAnAbandonedText(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := withAudience(t, conn)
	old := start(t, conn, id, broker.SMS)
	later := now.Add(campaign.Abandoned + time.Second)
	if got := look(t, conn, id, now.Add(time.Minute)).Texts[broker.SMS].Last.Status; got != campaign.Generating {
		t.Errorf("after a minute it is %s", got)
	}
	if got := look(t, conn, id, later).Texts[broker.SMS].Last.Status; got != campaign.TextFailed {
		t.Errorf("after two minutes it is %s", got)
	}
	if _, err := campaign.StartWriting(ctx, conn, id, broker.SMS, later); err != nil {
		t.Errorf("another text after two minutes: %v", err)
	}
	// The old one comes back after all: its row was given up.
	if written, err := old.Finish(ctx, conn, author(writing(t, map[string]string{"body": "Merhaba"})), quietly); err != nil || written.Current {
		t.Errorf("a text that was given up: %+v, %v", written, err)
	}
	if err := campaign.GiveUpWriting(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if n := count(t, conn, "select count(*) from content_versions where status = 'failed'"); n != 2 {
		t.Errorf("%d rows were given up, want both", n)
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

// A text that failed says why, also when it is looked at later: what was
// wrong was so for the longest name of the audience, and the page that reads
// the campaign has no names. The test is the Go reviewer's.
func TestAFailedTextKeepsItsReason(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := withAudience(t, conn)
	if _, err := conn.Exec(ctx, "update customers set first_name = $1 where id = 4", strings.Repeat("Ü", 50)); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("a", 100) + " {{first_name}}"
	written, err := start(t, conn, id, broker.SMS).Finish(ctx, conn, author(writing(t, map[string]string{"body": body})), quietly)
	if err != nil || len(written.Problems) != 1 {
		t.Fatalf("%+v, %v", written, err)
	}
	if last := look(t, conn, id, now).Texts[broker.SMS].Last; last == nil || len(last.Problems) != 1 || last.Problems[0] != written.Problems[0] {
		t.Errorf("the failed text has another reason: %+v, want %+v", last, written.Problems)
	}
	// Whoever writes it by hand is told the longest message, not only its length.
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", body, now); !strings.Contains(problem(err), "1 alıcıda") || !strings.Contains(problem(err), strings.Repeat("Ü", 50)+content.OptOut) {
		t.Errorf("the same text by hand: %v", err)
	}
}

// The API is gone when the correction is asked for. The first text is kept
// with what is wrong with it, for a person to correct.
func TestATextWhoseCorrectionDoesNotCome(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := withAudience(t, conn)
	calls := 0
	model := modelFunc(func(context.Context, llm.Request) (llm.Answer, error) {
		if calls++; calls == 1 {
			return llm.Answer{Text: `{"body":"www.ornek.com"}`, StopReason: llm.EndTurn}, nil
		}
		return llm.Answer{}, &llm.StatusError{Status: 401}
	})
	written, err := start(t, conn, id, broker.SMS).Finish(ctx, conn, campaign.Author{Model: model, Config: writer.DefaultConfig(), As: "x"}, quietly)
	var noAnswer *campaign.NoAnswer
	if !errors.As(err, &noAnswer) || written.Outcome != writer.Faulty || written.Body != "www.ornek.com" || written.Current {
		t.Errorf("%+v, %v", written, err)
	}
	if last := look(t, conn, id, now).Texts[broker.SMS].Last; last == nil || last.Status != campaign.TextFailed || last.Body != "www.ornek.com" || len(last.Problems) != 1 {
		t.Errorf("the row: %+v", last)
	}
}

// A character that PostgreSQL does not take is no reason to leave the row
// open. The words around it are kept. The test is the Go reviewer's.
func TestATextWithANULClosesItsRow(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := withAudience(t, conn)
	if _, err := conn.Exec(ctx, "update customers set first_name = $1 where id = 4", strings.Repeat("Ü", 50)); err != nil {
		t.Fatal(err)
	}
	for channel, fields := range map[string]map[string]string{
		broker.SMS:   {"body": "a\x00b {{\x00}}" + strings.Repeat("c", 90) + "{{first_name}}"},
		broker.Email: {"subject": "K\x00onu", "body": "a\x00b"},
	} {
		written, err := start(t, conn, id, channel).Finish(ctx, conn, author(writing(t, fields)), quietly)
		if err != nil || written.Outcome != writer.Faulty || !strings.HasPrefix(written.Body, "ab") {
			t.Errorf("%s: %+v, %v", channel, written, err)
		}
		if last := look(t, conn, id, now).Texts[channel].Last; last == nil || last.Status != campaign.TextFailed || last.Body != written.Body || channel == broker.Email && last.Subject != "Konu" {
			t.Errorf("%s: the row is %+v", channel, last)
		}
	}
	if n := count(t, conn, "select count(*) from content_versions where status = 'generating'"); n != 0 {
		t.Errorf("%d rows still say that they are being written", n)
	}
}

// noCommit is a database that is lost at the last moment.
type noCommit struct{ *pgx.Conn }

func (c noCommit) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := c.Conn.Begin(ctx)
	return lostTx{tx}, err
}

type lostTx struct{ pgx.Tx }

func (lostTx) Commit(context.Context) error { return errors.New("the connection is lost") }

// What was not stored is not ready, however good it was. The test is the Go
// reviewer's.
func TestATextThatWasNotStoredIsNotReady(t *testing.T) {
	conn := open(t)
	id := withAudience(t, conn)
	w := start(t, conn, id, broker.SMS)
	written, err := w.Finish(context.Background(), noCommit{conn}, author(writing(t, map[string]string{"body": "Merhaba"})), quietly)
	if err == nil || written.Outcome != writer.Failed || written.Current {
		t.Errorf("not stored, and told as %q, current %v, %v", written.Outcome, written.Current, err)
	}
}

// The campaign is approved while another text is on its way: what was
// approved stays the text of the campaign.
func TestALateTextDoesNotChangeAnApprovedCampaign(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	before := look(t, conn, id, now).Texts[broker.SMS].Current
	r := review(t, conn, id)
	w := start(t, conn, id, broker.SMS)
	if _, err := campaign.Approve(ctx, conn, id, r.ID, true, now); err != nil {
		t.Fatal(err)
	}
	if written, err := w.Finish(ctx, conn, author(writing(t, map[string]string{"body": "geç kalan metin"})), quietly); err != nil || written.Current {
		t.Errorf("%+v, %v; want a text that is not current", written, err)
	}
	if after := look(t, conn, id, now).Texts[broker.SMS].Current; before == nil || after == nil || after.Version != before.Version {
		t.Errorf("the text of an approved campaign was %+v and is %+v", before, after)
	}
}

// A person saves a text while one is being written. Theirs is the newest and
// the current one, and the campaign says all the same what is on its way:
// until it has ended, nobody can ask for another.
func TestATextOnItsWayIsShownNextToAPersons(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := withAudience(t, conn)
	start(t, conn, id, broker.SMS)
	if _, err := campaign.SetContent(ctx, conn, id, broker.SMS, "", "benim metnim", now); err != nil {
		t.Fatal(err)
	}
	texts := look(t, conn, id, now).Texts[broker.SMS]
	if texts.Current == nil || texts.Current.Body != "benim metnim" || texts.Last == nil || texts.Last.Status != campaign.Generating {
		t.Errorf("current %+v, last %+v", texts.Current, texts.Last)
	}
}
