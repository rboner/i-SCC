package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/content"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// ErrWriting: a text for this channel is being written already.
var ErrWriting = errors.New("a text for this channel is being written already")

// How long a text may take. After Abandoned a row that still says that it is
// being written is taken for one whose process is gone.
const (
	MaxWriting = 100 * time.Second
	Abandoned  = 2 * time.Minute
)

// The states of a text.
const (
	Generating = "generating"
	TextReady  = "ready"
	TextFailed = "failed"
)

// ChannelTexts are the texts of one channel that a person has to do with.
type ChannelTexts struct {
	// Current is the text the campaign would send, and nil when it has none.
	Current *TextView `json:"current"`
	// Last is another text that a person has to know of: one that is being
	// written, or the newest one, which failed or came too late.
	Last *TextView `json:"last"`
}

// TextView is a text as a person sees it.
type TextView struct {
	Channel string    `json:"channel"`
	Version int64     `json:"version"`
	Status  string    `json:"status"`
	Origin  string    `json:"origin"`
	Subject string    `json:"subject"`
	Body    string    `json:"body"`
	Current bool      `json:"current"`
	MadeAt  time.Time `json:"made_at"`
	// Problems are what stops a text that failed, and Warnings what it says
	// otherwise than the offer.
	Problems []content.Problem `json:"problems"`
	Warnings []content.Warning `json:"warnings"`
	// Parts is how many messages an SMS is charged as.
	Parts int `json:"parts,omitempty"`
}

// addTexts reads the texts of a campaign from the answer of the database.
func addTexts(s *Status, raw []byte, offer audience.Offer, now time.Time) error {
	if raw == nil {
		return nil
	}
	var all []TextView
	if err := json.Unmarshal(raw, &all); err != nil {
		return fmt.Errorf("the texts of campaign %d cannot be read: %w", s.ID, err)
	}
	for _, t := range all {
		t = t.against(offer, now)
		texts := s.Texts[t.Channel]
		if t.Current {
			texts.Current = &t
		} else {
			texts.Last = &t
		}
		s.Texts[t.Channel] = texts
	}
	return nil
}

// against fills in what follows from a text and is not stored with it.
func (t TextView) against(offer audience.Offer, now time.Time) TextView {
	text := content.Text{Channel: t.Channel, Subject: t.Subject, Body: t.Body}
	t.Warnings = []content.Warning{}
	if t.Status == Generating {
		if now.Sub(t.MadeAt) > Abandoned {
			t.Status = TextFailed
		}
		return t
	}
	if t.Body == "" {
		return t
	}
	t.Warnings = content.Compare(text, offer)
	if t.Channel == broker.SMS {
		_, body := content.Render(text, "")
		t.Parts = content.Parts(body)
	}
	return t
}

// Author is Claude as a writer of texts, and what is asked of it.
type Author struct {
	Model  llm.Model
	Config writer.Config
	// Log gets what is no error of a request, and may be nil.
	Log *slog.Logger
	// As is the name of the model in the database, or "mock".
	As string
}

// Writing is a text that is about to be written: its row is there and says
// so, and Finish has to be called.
type Writing struct {
	id, version, segmentVersion int64
	channel                     string
	before                      *int64 // the text of the channel when the writing began
	order                       writer.Order
	names                       []string
}

// Written is what came of it.
type Written struct {
	Outcome writer.Outcome `json:"outcome"`
	Version int64          `json:"version"`
	// Current is false when the text is not what the campaign would send:
	// it failed, or somebody wrote another text, or another rule, meanwhile.
	Current  bool              `json:"current"`
	Subject  string            `json:"subject"`
	Body     string            `json:"body"`
	Problems []content.Problem `json:"problems"`
	Warnings []content.Warning `json:"warnings"`
	Refused  string            `json:"refused,omitempty"`
	Reason   string            `json:"reason,omitempty"`
	Parts    int               `json:"parts,omitempty"`
}

// StartWriting opens the row of a text for one channel of a draft. It needs
// an audience that nobody has to decide about any more, and refuses a second
// text for the channel while one is being written.
func StartWriting(ctx context.Context, db DB, id int64, channel string, now time.Time) (*Writing, error) {
	if channel != broker.SMS && channel != broker.Email {
		return nil, invalid("%q is not a channel", channel)
	}
	w := &Writing{id: id, channel: channel}
	err := within(ctx, db, func(tx pgx.Tx) error {
		r, version, err := settledReading(ctx, tx, id, channel)
		if err != nil {
			return err
		}
		if err := giveUpAbandoned(ctx, tx, id, channel, now); err != nil {
			return err
		}
		if w.names, err = namesNow(ctx, tx, id, channel, now); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "select "+column(channel)+" from campaigns where id = $1", id).Scan(&w.before); err != nil {
			return fmt.Errorf("read the %s text of campaign %d: %w", channel, id, err)
		}
		w.segmentVersion = version
		w.order = writer.Order{Channel: channel, Audience: segment.Sentence(r.Segment, now), Offer: r.Offer, Longest: content.Longest(w.names)}
		for _, p := range r.Phrases {
			switch p.Role {
			case audience.RoleOffer:
				w.order.About = append(w.order.About, p.Text)
			case audience.RoleTone:
				w.order.Tone = append(w.order.Tone, p.Text)
			}
		}
		err = tx.QueryRow(ctx,
			`insert into content_versions (campaign_id, segment_version_id, channel, status, origin, created_at)
			 values ($1, $2, $3, 'generating', 'model', $4) returning id`, id, version, channel, now).Scan(&w.version)
		if err != nil {
			return fmt.Errorf("open the %s text of campaign %d: %w", channel, id, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return w, nil
}

// settledReading returns the audience a text can be written for: one that
// nobody has to decide about any more, and that goes out on the channel.
func settledReading(ctx context.Context, tx pgx.Tx, id int64, channel string) (r audience.Reading, version int64, err error) {
	brief, err := draft(ctx, tx, id)
	if err != nil {
		return r, 0, err
	}
	r, version, err = currentReading(ctx, tx, id, brief)
	switch {
	case err != nil:
		return r, 0, err
	case version == 0 || r.Segment.Scope != segment.Everyone && r.Segment.Rule == nil:
		return r, 0, invalid("the campaign has no audience yet: a text is written for an audience")
	case !slices.Contains(r.Channels, channel):
		return r, 0, invalid("the campaign does not go out by %s", channel)
	}
	if open := audience.Open(r.Phrases, r.Segment); len(open) > 0 {
		return r, 0, invalid("the phrase %q of the brief waits for a decision", open[0].Text)
	}
	return r, version, nil
}

// giveUpAbandoned makes way for a new text. It fails with ErrWriting while
// another one is being written. The campaign is locked, so nobody else looks at
// the same moment.
func giveUpAbandoned(ctx context.Context, tx pgx.Tx, id int64, channel string, now time.Time) error {
	var busy bool
	if err := tx.QueryRow(ctx,
		"select exists (select 1 from content_versions where campaign_id = $1 and channel = $2 and status = 'generating' and created_at > $3)",
		id, channel, now.Add(-Abandoned)).Scan(&busy); err != nil {
		return fmt.Errorf("look for a text of campaign %d that is being written: %w", id, err)
	}
	if busy {
		return ErrWriting
	}
	if _, err := tx.Exec(ctx, "update content_versions set status = 'failed' where campaign_id = $1 and channel = $2 and status = 'generating'", id, channel); err != nil {
		return fmt.Errorf("give up an old text of campaign %d: %w", id, err)
	}
	return nil
}

// Finish has the text written and closes its row, whatever happens to it.
// show gets what there is to see on the way.
//
// The text becomes the campaign's when it can be sent and nothing has
// happened since StartWriting: a text of a person, or another rule or offer,
// is not replaced by one that was asked for earlier.
func (w *Writing) Finish(ctx context.Context, db Pool, by Author, show func(writer.Event)) (Written, error) {
	asking, cancel := context.WithTimeout(ctx, MaxWriting)
	defer cancel()
	result, asked := writer.Write(asking, by.Model, by.Config, w.order, w.names, show, func(c llm.Call) {
		logCall(ctx, db, by.Log, w.channel, by.As, writer.PromptVersion(), c)
	})
	out := w.written(result)
	if result.Outcome == "" { // not even a first answer
		out.Outcome = writer.Failed
	}
	problems, err := json.Marshal(out.Problems)
	if err != nil {
		return out, fmt.Errorf("write down what is wrong with a text: %w", err)
	}

	// The row is closed also when the time was up or the caller has gone:
	// otherwise it would say for two minutes that a text is on its way.
	closing, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	err = within(closing, db, func(tx pgx.Tx) (err error) {
		out.Current, err = w.close(closing, tx, out, problems)
		return err
	})
	if err != nil {
		// Nothing was stored, whatever was found out on the way to it.
		out.Outcome, out.Current = writer.Failed, false
		return out, err
	}
	if asked != nil {
		return out, &NoAnswer{err: asked}
	}
	return out, nil
}

// written is a result as it is stored and shown.
func (w *Writing) written(result writer.Result) Written {
	out := Written{Outcome: result.Outcome, Version: w.version, Subject: result.Text.Subject, Body: result.Text.Body,
		Problems: result.Problems, Refused: result.Refused, Reason: result.Reason, Warnings: []content.Warning{}}
	if out.Problems == nil {
		out.Problems = []content.Problem{}
	}
	// PostgreSQL takes no NUL, and a model can write one. The row has to be
	// closed all the same, with the words that can be kept.
	out.Subject, out.Body = content.Storable(out.Subject), content.Storable(out.Body)
	for i, p := range out.Problems {
		out.Problems[i].Text, out.Problems[i].Example = content.Storable(p.Text), content.Storable(p.Example)
	}
	if out.Body != "" {
		out.Warnings = content.Compare(result.Text, w.order.Offer)
		if w.channel == broker.SMS {
			_, body := content.Render(result.Text, "")
			out.Parts = content.Parts(body)
		}
	}
	return out
}

// close writes the text into its row, and makes it the campaign's when that is
// still as it was at the start.
func (w *Writing) close(ctx context.Context, tx pgx.Tx, out Written, problems []byte) (current bool, err error) {
	var status string
	var now *int64
	var same bool
	err = tx.QueryRow(ctx,
		`select c.status, c.`+column(w.channel)+`, coalesce(cur.rule = mine.rule and cur.offer = mine.offer and cur.brief_hash = mine.brief_hash, false)
		 from campaigns c left join segment_versions cur on cur.id = c.current_segment_version_id
		 join segment_versions mine on mine.id = $2 where c.id = $1 for update of c`, w.id, w.segmentVersion).Scan(&status, &now, &same)
	if err != nil {
		return false, fmt.Errorf("read campaign %d: %w", w.id, err)
	}
	state := TextFailed
	if out.Outcome == writer.Ready {
		state = TextReady
	}
	tag, err := tx.Exec(ctx,
		`update content_versions set status = $2, subject = case when channel = 'email' then nullif($3, '') end, body = nullif($4, ''), problems = $5
		 where id = $1 and status = 'generating'`, w.version, state, out.Subject, out.Body, problems)
	if err != nil {
		return false, fmt.Errorf("close the %s text of campaign %d: %w", w.channel, w.id, err)
	}
	if tag.RowsAffected() != 1 {
		return false, fmt.Errorf("the %s text %d of campaign %d was given up before it was finished", w.channel, w.version, w.id)
	}
	untouched := (now == nil) == (w.before == nil) && (now == nil || *now == *w.before)
	if state != TextReady || status != "draft" || !same || !untouched {
		return false, nil
	}
	if _, err := tx.Exec(ctx, "update campaigns set "+column(w.channel)+" = $2 where id = $1", w.id, w.version); err != nil {
		return false, fmt.Errorf("make the %s text the current one of campaign %d: %w", w.channel, w.id, err)
	}
	return true, nil
}

// GiveUpWriting closes the rows that a process left behind that is gone. The
// API calls it when it starts, before it takes a request.
func GiveUpWriting(ctx context.Context, db Pool) error {
	if _, err := db.Exec(ctx, "update content_versions set status = 'failed' where status = 'generating'"); err != nil {
		return fmt.Errorf("give up the texts that were being written: %w", err)
	}
	return nil
}

// column is the column of a campaign that holds its text for a channel. It
// is one of two fixed words, never a value of the caller.
func column(channel string) string {
	if channel == broker.Email {
		return "current_email_content_version_id"
	}
	return "current_sms_content_version_id"
}
