package campaign_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// reader is a model that gives one answer to every brief, and does
// something first when it is asked.
type reader struct {
	answer llm.Answer
	err    error
	asked  int
	first  func()
	limit  time.Duration // what the call was given, and 0 for no limit
}

func (r *reader) Ask(ctx context.Context, _ llm.Request) (llm.Answer, error) {
	r.asked++
	if at, limited := ctx.Deadline(); limited {
		r.limit = time.Until(at)
	}
	if r.first != nil {
		r.first()
	}
	return r.answer, r.err
}

func (r *reader) asker() campaign.Asker {
	return campaign.Asker{Model: r, Config: audience.DefaultConfig(), As: "a-model"}
}

// The brief of these tests and its answer: a city that is known, a phrase
// that is not, and an offer.
const brief = "Oradaki podcast dinleyen müşterilere %10 indirim"

func phrase(text, role, verdict string, ids ...string) audience.Phrase {
	if ids == nil {
		ids = []string{}
	}
	return audience.Phrase{Text: text, Role: role, Verdict: verdict, ConditionIDs: ids}
}

func answering(t *testing.T, scope string, rule *segment.Rule, phrases ...audience.Phrase) *reader {
	t.Helper()
	discount := "%10"
	encoded, err := json.Marshal(map[string]any{
		"criteria": phrases, "scope": scope, "rule": rule, "channels": both,
		"offer": map[string]*string{"discount": &discount, "code": nil, "ends": nil},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &reader{answer: llm.Answer{Text: string(encoded), StopReason: llm.EndTurn, InputTokens: 100, OutputTokens: 50}}
}

func halfKnown(t *testing.T) *reader {
	return answering(t, "filtered", in(here).Rule, phrase("Oradaki", "audience", "mapped", "c1"),
		phrase("podcast dinleyen müşterilere", "audience", "unsupported"), phrase("%10 indirim", "offer", "mapped"))
}

func draftWith(t *testing.T, conn *pgx.Conn, brief string) int64 {
	t.Helper()
	id, err := campaign.Create(context.Background(), conn, brief)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func readBrief(t *testing.T, conn *pgx.Conn, r *reader, id int64) campaign.Reading {
	t.Helper()
	reading, err := campaign.ReadBrief(context.Background(), conn, r.asker(), id, false, now)
	if err != nil {
		t.Fatal(err)
	}
	return reading
}

func problem(err error) string {
	var invalid *campaign.Invalid
	if errors.As(err, &invalid) {
		return strings.Join(invalid.Problems, "; ")
	}
	return ""
}

// texts gives a campaign its two texts.
func texts(t *testing.T, conn *pgx.Conn, id int64) {
	t.Helper()
	for channel, subject := range map[string]string{broker.SMS: "", broker.Email: "Offer"} {
		if _, err := campaign.SetContent(context.Background(), conn, id, channel, subject, "hello", now); err != nil {
			t.Fatal(err)
		}
	}
}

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

// The same brief is not paid for twice, also in another campaign, as long as
// the model, the effort and everything else that made the answer are the
// same. Only the model's own answer is used again, without what a person did
// with it.
func TestAnAnswerIsUsedAgain(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	first := draftWith(t, conn, brief)
	r := halfKnown(t)
	reading := readBrief(t, conn, r, first)
	if _, _, err := campaign.DropPhrase(ctx, conn, first, reading.Version, 1, now); err != nil {
		t.Fatal(err)
	}
	second := draftWith(t, conn, brief)
	again := readBrief(t, conn, r, second)
	if r.asked != 1 || !again.Stored || !again.Current || again.Outcome != audience.NeedsDecision || !again.Phrases[1].Open {
		t.Errorf("the same brief in another campaign: asked %d times, %+v", r.asked, again)
	}
	if n := count(t, conn, "select count(*) from segment_versions where campaign_id = $1 and origin = 'model' and id = (select current_segment_version_id from campaigns where id = $1)", second); n != 1 {
		t.Error("the second campaign did not get a version of its own")
	}

	ask := func(what string, change func(a *campaign.Asker), brief string, fresh bool) {
		t.Helper()
		before := r.asked
		id := draftWith(t, conn, brief)
		a := r.asker()
		change(&a)
		if got, err := campaign.ReadBrief(ctx, conn, a, id, fresh, now); err != nil || got.Stored || r.asked != before+1 {
			t.Errorf("%s: stored %v after %d calls, %v; want the model to be asked", what, got.Stored, r.asked-before, err)
		}
	}
	same := func(*campaign.Asker) {}
	ask("asked for a fresh answer", same, brief, true)
	ask("another brief", same, brief+" !", false)
	ask("another model", func(a *campaign.Asker) { a.As = "mock" }, brief, false)
	ask("another effort", func(a *campaign.Asker) { a.Config.Effort = "high" }, brief, false)
	for column, value := range map[string]string{"prompt_version": "old", "schema_version": "0", "catalog_version": "0"} {
		if _, err := conn.Exec(ctx, "update segment_versions set "+column+" = $1 where origin = 'model'", value); err != nil {
			t.Fatal(err)
		}
		ask("another "+column, same, brief, false)
	}
	// What is stored was checked, so it is kept with the code that checked it.
	var stored string
	if err := conn.QueryRow(ctx, "select schema_version from segment_versions where origin = 'model' order by id desc limit 1").Scan(&stored); err != nil || stored != campaign.SchemaVersion+"-"+audience.ChecksVersion() || len(audience.ChecksVersion()) != 12 {
		t.Errorf("stored as %q, %v", stored, err)
	}
	// The stand-in costs nothing, and what it understands changes with the code.
	ask("the stand-in", func(a *campaign.Asker) { a.As, a.Free = "mock", true }, brief, false)
	ask("the stand-in once more", func(a *campaign.Asker) { a.As, a.Free = "mock", true }, brief, false)
}

// No lock is held while the model answers. What happened in the meantime
// wins: the late answer is kept, and is not the campaign's.
func TestALateAnswerDoesNotTakeThePlaceOfAPerson(t *testing.T) {
	ctx := context.Background()
	conn, database := openAt(t)
	other := testdb.Connect(t, database)
	for what, c := range map[string]struct {
		meanwhile func(id int64) error
		want      string // the version that is the campaign's, by its origin
		had       bool   // the campaign had an audience and texts when the model was asked
	}{
		"another rule in the place of one": {func(id int64) error {
			_, _, err := campaign.SetSegment(ctx, other, id, in(elsewhere), both, nil, now)
			return err
		}, "human", true},
		"another text": {func(id int64) error {
			_, err := campaign.SetContent(ctx, other, id, broker.SMS, "", "a new text", now)
			return err
		}, "human", true},
		"another brief": {func(id int64) error { return campaign.SetBrief(ctx, other, id, "another brief") }, "", false},
		"a rule of a person": {func(id int64) error {
			_, _, err := campaign.SetSegment(ctx, other, id, in(elsewhere), both, nil, now)
			return err
		}, "human", false},
	} {
		id := draftWith(t, conn, brief)
		if c.had {
			if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, nil, now); err != nil {
				t.Fatal(err)
			}
			texts(t, conn, id)
		}
		r := halfKnown(t)
		r.first = func() {
			if err := c.meanwhile(id); err != nil {
				t.Fatalf("%s, while the model answers: %v", what, err)
			}
		}
		reading, err := campaign.ReadBrief(ctx, conn, r.asker(), id, true, now)
		if err != nil || reading.Current || reading.Version == 0 {
			t.Errorf("%s: %+v, %v; want an answer that is kept and not current", what, reading, err)
		}
		var origin string
		if err := conn.QueryRow(ctx, "select coalesce(s.origin, '') from campaigns c left join segment_versions s on s.id = c.current_segment_version_id where c.id = $1", id).Scan(&origin); err != nil {
			t.Fatal(err)
		}
		if origin != c.want {
			t.Errorf("%s: the audience of the campaign is of %q, want %q", what, origin, c.want)
		}
		if n := count(t, conn, "select count(*) from campaigns c join content_versions t on t.id = c.current_sms_content_version_id where c.id = $1 and t.body = 'a new text'", id); what == "another text" && n != 1 {
			t.Errorf("%s: the text somebody wrote meanwhile is not the campaign's any more", what)
		}
	}
	// Approved in the meantime.
	id := draftWith(t, conn, brief)
	if _, _, err := campaign.SetSegment(ctx, conn, id, in(here), both, nil, now); err != nil {
		t.Fatal(err)
	}
	texts(t, conn, id)
	r := halfKnown(t)
	r.first = func() {
		if _, err := approve(ctx, other, id, false, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := campaign.ReadBrief(ctx, conn, r.asker(), id, true, now); !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("approved while the model answers: %v", err)
	}
	if _, err := campaign.ReadBrief(ctx, conn, r.asker(), id, true, now); !errors.Is(err, campaign.ErrApproved) || r.asked != 1 {
		t.Errorf("an approved campaign: %v, asked %d times; want no call", err, r.asked)
	}
}

// Another brief takes the audience and the texts of the old one away. The
// same brief again changes nothing.
func TestAnotherBrief(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	if err := campaign.SetBrief(ctx, conn, id, "  a brief "); err != nil {
		t.Fatal(err)
	}
	if status, err := campaign.Read(ctx, conn, id, now); err != nil || status.Version == 0 {
		t.Errorf("the same brief again: %+v, %v", status, err)
	}
	for what, text := range map[string]string{"nothing": "  ", "a NUL": "a\x00b"} {
		if err := campaign.SetBrief(ctx, conn, id, text); problem(err) == "" {
			t.Errorf("%s as a brief: %v", what, err)
		}
	}
	if err := campaign.SetBrief(ctx, conn, id, "another brief"); err != nil {
		t.Fatal(err)
	}
	status, err := campaign.Read(ctx, conn, id, now)
	if err != nil || status.Brief != "another brief" || status.Version != 0 || status.Audience != nil || status.Rule != "" {
		t.Errorf("another brief: %+v, %v", status, err)
	}
	if n := count(t, conn, "select count(*) from campaigns where id = $1 and current_sms_content_version_id is null and current_email_content_version_id is null", id); n != 1 {
		t.Error("the texts of the old brief are still the campaign's")
	}
	if _, err := approve(ctx, conn, id, false, now); !strings.Contains(problem(err), "no audience") {
		t.Errorf("an approval without an audience for the new brief: %v", err)
	}
	if err := campaign.SetBrief(ctx, conn, 999, "x"); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("a campaign that does not exist: %v", err)
	}

	// The approval looks for itself, whatever way the brief was changed.
	id = ready(t, conn)
	if _, err := conn.Exec(ctx, "update campaigns set brief = 'changed behind its back' where id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := approve(ctx, conn, id, false, now); !strings.Contains(problem(err), "another brief") {
		t.Errorf("an audience of another brief: %v", err)
	}
	if err := campaign.SetBrief(ctx, conn, id, "a brief"); err != nil {
		t.Fatal(err)
	}
	approved := ready(t, conn)
	if _, err := approve(ctx, conn, approved, false, now); err != nil {
		t.Fatal(err)
	}
	if err := campaign.SetBrief(ctx, conn, approved, "x"); !errors.Is(err, campaign.ErrApproved) {
		t.Errorf("another brief for an approved campaign: %v", err)
	}
}

// Every call is written down, with what was wrong and what it cost, and
// nothing of the brief. An answer nobody can use leaves the campaign as it was.
func TestEveryCallIsWrittenDown(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	readBrief(t, conn, halfKnown(t), id)
	before := count(t, conn, "select current_segment_version_id::int from campaigns where id = $1", id)

	refused := &reader{answer: llm.Answer{StopReason: llm.Refusal, Refused: "cyber"}}
	if r, err := campaign.ReadBrief(ctx, conn, refused.asker(), id, true, now); err != nil || r.Outcome != audience.Refused || r.Refused != "cyber" || !r.Current || r.Version != 0 || r.Warnings == nil || r.Channels == nil || r.Phrases == nil {
		t.Errorf("a refusal: %+v, %v", r, err)
	}
	// An answer with a mistake whose correction has it too is shown, and is
	// not the campaign's.
	made := answering(t, "filtered", in(here).Rule, phrase("not in the brief", "audience", "mapped", "c1"))
	if r, err := campaign.ReadBrief(ctx, conn, made.asker(), id, true, now); err != nil || r.Outcome != audience.Unusable || len(r.Problems) == 0 || r.Version != 0 || len(r.Phrases) != 1 {
		t.Errorf("an answer that cannot be used: %+v, %v", r, err)
	}
	cut := &reader{answer: llm.Answer{StopReason: llm.MaxTokens}}
	if r, err := campaign.ReadBrief(ctx, conn, cut.asker(), id, true, now); err != nil || r.Outcome != audience.Failed || len(r.Problems) == 0 || r.Version != 0 {
		t.Errorf("an answer that is cut off twice: %+v, %v", r, err)
	}
	gone := &reader{err: errors.New("the connection is gone")}
	var noAnswer *campaign.NoAnswer
	if _, err := campaign.ReadBrief(ctx, conn, gone.asker(), id, true, now); !errors.As(err, &noAnswer) {
		t.Errorf("no answer at all: %v", err)
	}
	if after := count(t, conn, "select current_segment_version_id::int from campaigns where id = $1", id); after != before {
		t.Error("an answer nobody can use changed the audience of the campaign")
	}

	rows, err := conn.Query(ctx, "select attempt || ' ' || coalesce(stop_reason, '-') || ' ' || array_to_string(error_codes, ',') || ' ' || coalesce(output_tokens, 0) from llm_calls where step = 'audience' and model = 'a-model' and prompt_version = $1 order by id", audience.PromptVersion())
	if err != nil {
		t.Fatal(err)
	}
	calls, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1 end_turn  50", "1 refusal refused 0", "1 end_turn phrase_not_in_brief 50", "2 end_turn phrase_not_in_brief 50", "1 max_tokens cut_off 0", "2 max_tokens cut_off 0", "1 - no_answer 0", "2 - no_answer 0"}
	if !slices.Equal(calls, want) {
		t.Errorf("the calls: %q, want %q", calls, want)
	}
}

// A caller that went away in the middle leaves a call behind that was paid for.
func TestACallIsWrittenDownWhenItsCallerHasGone(t *testing.T) {
	conn, pool := openPool(t)
	id := draftWith(t, conn, brief)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := halfKnown(t)
	r.first = cancel
	if _, err := campaign.ReadBrief(ctx, pool, r.asker(), id, true, now); err == nil {
		t.Error("a caller that has gone got an answer")
	}
	if n := count(t, conn, "select count(*) from llm_calls"); n != 1 {
		t.Errorf("%d calls are written down, want 1", n)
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

// A call that cannot be written down is no reason to throw its answer away,
// which was paid for. The log says so.
func TestAnAnswerIsKeptWhenItsCallCannotBeWrittenDown(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := draftWith(t, conn, brief)
	if _, err := conn.Exec(ctx, "drop table llm_calls"); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	ask := halfKnown(t).asker()
	ask.Log = slog.New(slog.NewTextHandler(&log, nil))
	if reading, err := campaign.ReadBrief(ctx, conn, ask, id, false, now); err != nil || reading.Version == 0 {
		t.Errorf("%+v, %v; want the answer", reading, err)
	}
	if !strings.Contains(log.String(), "llm_calls") {
		t.Errorf("the log: %q", log.String())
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

// openPool returns the database of open as one connection and as a pool, for
// a test whose caller goes away: a connection goes with its caller.
func openPool(t *testing.T) (*pgx.Conn, *pgxpool.Pool) {
	t.Helper()
	conn, database := openAt(t)
	pool, err := pgxpool.New(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return conn, pool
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
