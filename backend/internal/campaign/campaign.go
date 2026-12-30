// Package campaign holds what a marketer does with a campaign before it is
// sent: a brief, the rule of its audience, a text for each channel, and the
// approval, which writes the rows of the sending path.
//
// This is the plain form of it. The rule and the texts are written by a
// person; the model that proposes them, the checks of a text, and the review
// that an approval is bound to come later, and add to this without changing
// what an approval writes.
package campaign

import (
	"bytes"
	"context"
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
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// SchemaVersion is the version of the form in which a rule is stored: the
// whole segment, its scope and its rule, as the rule language writes it.
const SchemaVersion = "1"

// The errors a caller can do something about.
var (
	// ErrNotFound: there is no campaign with this id.
	ErrNotFound = errors.New("there is no such campaign")
	// ErrApproved: the campaign was approved, and nothing of it changes any more.
	ErrApproved = errors.New("the campaign is approved, and nothing of it can be changed")
	// ErrEmpty: nobody would get a message.
	ErrEmpty = errors.New("nobody would get a message: a campaign without a recipient cannot be approved")
	// ErrEveryone: the audience is every customer or nearly, and the request
	// for the review did not say so.
	ErrEveryone = errors.New("the audience is every customer, or at least nine in ten: the request for the review has to say that this is meant, with \"everyone\": true")
	// ErrApprovedOther: the campaign was approved, and from another review
	// than the one that is named.
	ErrApprovedOther = errors.New("the campaign was approved from another review than the one named: what was sent may not be what that one showed")
)

// Invalid is a request that cannot be taken as it is, with what is wrong
// with it, in words for the person who made it.
type Invalid struct {
	Problems []string
	// OfText says that the problems are those of a text. They are in the
	// language of the person who writes it, as everything said about a text.
	OfText bool
}

func (e *Invalid) Error() string { return strings.Join(e.Problems, "; ") }

func invalid(format string, args ...any) error {
	return &Invalid{Problems: []string{fmt.Sprintf(format, args...)}}
}

// storable says whether PostgreSQL can hold a text: it takes no NUL, and
// nothing that is not UTF-8.
func storable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// holdsNUL says whether a JSON text has the escape of a NUL in one of its
// strings, which PostgreSQL does not take into a jsonb column.
func holdsNUL(encoded []byte) bool {
	for i := 0; i < len(encoded); i++ {
		if encoded[i] != '\\' {
			continue
		}
		if bytes.HasPrefix(encoded[i:], []byte(`\u0000`)) {
			return true
		}
		i++ // what follows a backslash belongs to it
	}
	return false
}

// DB is a pool.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Create makes a campaign from a brief. It is a draft until it is approved.
func Create(ctx context.Context, db DB, brief string) (id int64, err error) {
	brief, err = checkBrief(brief)
	if err != nil {
		return 0, err
	}
	err = within(ctx, db, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "insert into campaigns (brief) values ($1) returning id", brief).Scan(&id)
	})
	return id, err
}

// draft locks a campaign and returns its brief. It fails when there is no
// such campaign and when it is approved.
func draft(ctx context.Context, tx pgx.Tx, id int64) (brief string, err error) {
	var status string
	err = tx.QueryRow(ctx, "select brief, status from campaigns where id = $1 for update", id).Scan(&brief, &status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", ErrNotFound
	case err != nil:
		return "", fmt.Errorf("read campaign %d: %w", id, err)
	case status != "draft":
		return "", ErrApproved
	}
	return brief, nil
}

// SetSegment gives a draft the rule of its audience and the channels it goes
// out on, as a new version, and returns the id of that version and the rule
// in words. A rule that the rule language does not accept is Invalid.
//
// What the model made of the brief goes along: the phrases with what was
// decided about them, the offer, and the warnings that are still true. A
// phrase whose condition is gone waits for a decision again. offer is nil
// when it stays as it is.
//
// The texts stay. When the rule or the offer is another one than they were
// written for they are stale, and the review of the campaign says so.
func SetSegment(ctx context.Context, db DB, id int64, s segment.Segment, channels []string, offer *audience.Offer, now time.Time) (version int64, sentence string, err error) {
	checked, problems := segment.Check(s)
	if len(problems) > 0 {
		wrong := &Invalid{}
		for _, p := range problems {
			wrong.Problems = append(wrong.Problems, p.String())
		}
		return 0, "", wrong
	}
	channels, err = knownChannels(channels)
	if err != nil {
		return 0, "", err
	}
	err = within(ctx, db, func(tx pgx.Tx) error {
		brief, err := draft(ctx, tx, id)
		if err != nil {
			return err
		}
		r, _, err := currentReading(ctx, tx, id, brief)
		if err != nil {
			return err
		}
		before := r.Segment
		checked = audience.Edited(before, checked, r.Phrases)
		r.Segment, r.Channels = checked, channels
		if offer != nil {
			r.Offer = *offer
		}
		r.Warnings = audience.Carry(r.Warnings, before, checked, r.Offer)
		version, err = writeVersion(ctx, tx, id, hashOf(brief), r, nil, true)
		return err
	})
	if err != nil {
		return 0, "", err
	}
	return version, segment.Sentence(checked, now), nil
}

// knownChannels returns the channels in a fixed order, each once.
func knownChannels(channels []string) ([]string, error) {
	var known []string
	for _, channel := range []string{broker.SMS, broker.Email} {
		if slices.Contains(channels, channel) {
			known = append(known, channel)
		}
	}
	for _, channel := range channels {
		if channel != broker.SMS && channel != broker.Email {
			return nil, invalid("%q is not a channel: a campaign goes out by sms, by email or by both", channel)
		}
	}
	if len(known) == 0 {
		return nil, invalid("a campaign needs a channel: sms, email or both")
	}
	return known, nil
}

// SetContent gives a draft its text for one channel, as a new version that
// belongs to the current rule. An e-mail has a subject, an SMS has none.
//
// It passes the same rules as a text of the model, measured for the people
// the rule selects now. A text that breaks one is not stored.
func SetContent(ctx context.Context, db DB, id int64, channel, subject, body string, now time.Time) (version int64, err error) {
	if channel != broker.SMS && channel != broker.Email {
		return 0, invalid("%q is not a channel", channel)
	}
	text := content.Tidy(content.Text{Channel: channel, Subject: subject, Body: body})
	err = within(ctx, db, func(tx pgx.Tx) error {
		if _, err := draft(ctx, tx, id); err != nil {
			return err
		}
		var segmentVersion *int64
		var channels []string
		err := tx.QueryRow(ctx,
			`select c.current_segment_version_id, coalesce(s.channels, '{}') from campaigns c
			 left join segment_versions s on s.id = c.current_segment_version_id where c.id = $1`, id).Scan(&segmentVersion, &channels)
		if err != nil {
			return fmt.Errorf("read the rule of campaign %d: %w", id, err)
		}
		if segmentVersion == nil {
			return invalid("the campaign has no audience yet: a text is written for an audience")
		}
		if !slices.Contains(channels, channel) {
			return invalid("the campaign does not go out by %s", channel)
		}
		names, err := namesNow(ctx, tx, id, channel, now)
		if err != nil {
			return err
		}
		if err := asInvalid(content.Check(text, names)); err != nil {
			return err
		}
		var subjectOrNone *string
		if channel == broker.Email {
			subjectOrNone = &text.Subject
		}
		var parts *int
		if channel == broker.SMS {
			most := content.MostParts(text, names)
			parts = &most
		}
		err = tx.QueryRow(ctx,
			`insert into content_versions (campaign_id, segment_version_id, channel, status, subject, body, origin, parts)
			 values ($1, $2, $3, 'ready', $4, $5, 'human', $6) returning id`,
			id, *segmentVersion, channel, subjectOrNone, text.Body, parts).Scan(&version)
		if err != nil {
			return fmt.Errorf("write the %s text of campaign %d: %w", channel, id, err)
		}
		if _, err := tx.Exec(ctx, "update campaigns set "+column(channel)+" = $2 where id = $1", id, version); err != nil {
			return fmt.Errorf("make the %s text the current one of campaign %d: %w", channel, id, err)
		}
		return nil
	})
	return version, err
}

// Counts says, for one channel, what became of the customers the rule
// selects.
//
// Of an approval that was given before, only Sending is known: the other
// numbers are those of a moment that is over, and nothing kept them. They
// are left out of the JSON then, and not written as zeros.
type Counts struct {
	// Matched is how many customers the rule selects.
	Matched int `json:"matched"`
	// NoAddress and NoConsent cannot be written to on this channel.
	NoAddress int `json:"no_address"`
	NoConsent int `json:"no_consent"`
	// Duplicate have an address that a customer with a lower id has too:
	// an address gets one message.
	Duplicate int `json:"duplicate"`
	// Sending is how many messages the approval wrote.
	Sending int `json:"sending"`
	// SendingOnly says that Sending is the one number that is known.
	SendingOnly bool `json:"-"`
}

// MarshalJSON leaves out the numbers that are not known.
func (c Counts) MarshalJSON() ([]byte, error) {
	if c.SendingOnly {
		return json.Marshal(struct {
			Sending int `json:"sending"`
		}{c.Sending})
	}
	type all Counts // the same fields, without this method
	return json.Marshal(all(c))
}

// Approval is what an approval did.
type Approval struct {
	// Already says that the campaign had been approved before, from this very
	// review: a second click changes nothing, and is told how many messages
	// each channel of the campaign has.
	Already  bool              `json:"already"`
	Channels map[string]Counts `json:"channels"`
}

// person is somebody who gets a message.
type person struct {
	customer int64
	address  string
	name     string // to greet with, and empty for the neutral word
}

func greetings(people []person) []string {
	names := make([]string, len(people))
	for i, p := range people {
		names[i] = p.name
	}
	return names
}

// asInvalid returns the problems of a text as an error, or nil without any.
func asInvalid(problems []content.Problem) error {
	if len(problems) == 0 {
		return nil
	}
	wrong := &Invalid{OfText: true}
	for _, p := range problems {
		if p.Example != "" {
			p.Text += " En uzun örnek: " + p.Example
		}
		wrong.Problems = append(wrong.Problems, p.Text)
	}
	return wrong
}

// namesNow returns the names a text of a draft would greet with if it went
// out now. A rule that cannot be run has nobody: whether it can is not a
// question about the text.
func namesNow(ctx context.Context, tx pgx.Tx, id int64, channel string, now time.Time) ([]string, error) {
	var rule []byte
	err := tx.QueryRow(ctx, "select s.rule from campaigns c join segment_versions s on s.id = c.current_segment_version_id where c.id = $1", id).Scan(&rule)
	if err != nil {
		return nil, fmt.Errorf("read the rule of campaign %d: %w", id, err)
	}
	if rule == nil {
		return nil, nil
	}
	var s segment.Segment
	if err := json.Unmarshal(rule, &s); err != nil {
		return nil, fmt.Errorf("the stored rule of campaign %d cannot be read: %w", id, err)
	}
	if _, problems := segment.Check(s); len(problems) > 0 {
		return nil, nil
	}
	ids, err := segment.Audience(ctx, tx, s, now)
	if err != nil {
		return nil, fmt.Errorf("work out the audience of campaign %d: %w", id, err)
	}
	_, people, err := reach(ctx, tx, channel, ids)
	if err != nil {
		return nil, fmt.Errorf("work out who of campaign %d can be reached by %s: %w", id, channel, err)
	}
	return greetings(people), nil
}

// reach returns, for one channel, who of the customers of an audience gets a
// message, and with which name.
//
// An address gets one message: of several customers with one address, the
// one with the lowest id stands for it. The first name is used when the
// customer has one and the address belongs to nobody else, in the whole
// table and not only in this audience: a message to a number that two
// people share must not greet one of them by name.
func reach(ctx context.Context, tx pgx.Tx, channel string, ids []int64) (Counts, []person, error) {
	counts := Counts{Matched: len(ids)}
	rows, err := tx.Query(ctx,
		`with holders as (
		     select case $1 when 'sms' then phone else email end as address, count(*) as n from customers group by 1
		 )
		 select r.customer_id, coalesce(r.address, ''), coalesce(r.unreachable_reason, ''), coalesce(c.first_name, ''), coalesce(h.n, 0)
		 from channel_reach r
		 join customers c on c.id = r.customer_id
		 left join holders h on h.address = r.address
		 where r.channel = $1 and r.customer_id = any($2)
		 order by r.customer_id`, channel, ids)
	if err != nil {
		return counts, nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var people []person
	for rows.Next() {
		var customer int64
		var address, reason, firstName string
		var holders int
		if err := rows.Scan(&customer, &address, &reason, &firstName, &holders); err != nil {
			return counts, nil, err
		}
		switch {
		case reason == "no_address":
			counts.NoAddress++
		case reason != "":
			counts.NoConsent++
		case seen[address]:
			counts.Duplicate++
		default:
			seen[address] = true
			name := ""
			if holders == 1 {
				name = strings.TrimSpace(firstName)
			}
			people = append(people, person{customer, address, name})
		}
	}
	counts.Sending = len(people)
	return counts, people, rows.Err()
}

// written fills in, for a campaign that was approved before, how many rows
// each of its channels has: also for a channel that has none.
func written(ctx context.Context, tx pgx.Tx, id int64, channels map[string]Counts) error {
	rows, err := tx.Query(ctx,
		`select of.channel, (select count(*) from deliveries d where d.campaign_id = c.id and d.channel = of.channel)
		 from campaigns c join segment_versions s on s.id = c.current_segment_version_id, unnest(s.channels) as of(channel)
		 where c.id = $1`, id)
	if err != nil {
		return fmt.Errorf("count the rows of campaign %d: %w", id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var channel string
		var n int
		if err := rows.Scan(&channel, &n); err != nil {
			return fmt.Errorf("count the rows of campaign %d: %w", id, err)
		}
		channels[channel] = Counts{Sending: n, SendingOnly: true}
	}
	return rows.Err()
}

// Status is a campaign and where its messages are.
type Status struct {
	ID     int64  `json:"id"`
	Brief  string `json:"brief"`
	Status string `json:"status"`
	// Rule is the current rule in words, and empty while there is none, or
	// none that can be told; RuleProblem then says so. Its dates are those
	// of the moment it is read at while the campaign is a draft, and those
	// of the review that was approved afterwards: the rule that was run.
	Rule     string   `json:"rule"`
	Channels []string `json:"channels"`
	// RuleProblem says why Rule is empty although the campaign has a rule:
	// the rule language no longer accepts the one that is stored.
	RuleProblem string `json:"rule_problem,omitempty"`
	// Version is the version of the audience, and 0 while there is none.
	// Whoever decides about a phrase names the version they looked at.
	Version int64 `json:"version,omitempty"`
	// Audience is what the brief was read as, or a person wrote.
	Audience *View `json:"audience,omitempty"`
	// Texts has the texts of each channel that has one.
	Texts map[string]ChannelTexts `json:"texts"`
	// Deliveries has, for each channel, how many rows are in which state.
	Deliveries map[string]map[string]int `json:"deliveries"`
}

// Reader is a pool or a connection.
type Reader interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Read returns a campaign as it is at one moment. It asks PostgreSQL once:
// with a question for the campaign and another for its rows, an approval
// between the two would give a draft that has rows.
func Read(ctx context.Context, db Reader, id int64, now time.Time) (Status, error) {
	s := Status{ID: id, Channels: []string{}, Deliveries: map[string]map[string]int{}, Texts: map[string]ChannelTexts{}}
	var rule, criteria, offer, warnings, texts []byte
	var version *int64
	// What was approved is the audience of the moment of its review. A
	// campaign from before there were reviews has the moment of its rows.
	var approved *time.Time
	err := db.QueryRow(ctx,
		`select c.brief, c.status, s.id, s.rule, s.criteria, s.offer, s.warnings, coalesce(s.channels, '{}'),
		        coalesce((select r.as_of from reviews r where r.campaign_id = c.id and r.approved_at is not null),
		                 (select min(d.created_at) from deliveries d where d.campaign_id = c.id)),
		        coalesce((select jsonb_object_agg(by_channel.channel, by_channel.states)
		                  from (select by_state.channel, jsonb_object_agg(by_state.state, by_state.n) as states
		                        from (select d.channel, d.state, count(*) as n from deliveries d
		                              where d.campaign_id = c.id group by d.channel, d.state) by_state
		                        group by by_state.channel) by_channel), '{}'),
		        (select jsonb_agg(jsonb_build_object('channel', t.channel, 'version', t.id, 'status', t.status, 'origin', t.origin,
		                    'subject', coalesce(t.subject, ''), 'body', coalesce(t.body, ''), 'made_at', t.created_at, 'current', t.current, 'problems', t.problems, 'stale', t.stale, 'parts', coalesce(t.parts, 0)) order by t.status = 'generating', t.id)
		         from (select v.*, coalesce(v.id in (c.current_sms_content_version_id, c.current_email_content_version_id), false) as current,
		                      not coalesce(w.rule = s.rule and w.offer = s.offer, false) as stale,
		                      row_number() over (partition by v.channel order by v.id desc) as age
		               from content_versions v join segment_versions w on w.id = v.segment_version_id where v.campaign_id = c.id) t
		         where t.current or t.age = 1 or t.status = 'generating')
		 from campaigns c
		 left join segment_versions s on s.id = c.current_segment_version_id where c.id = $1`, id).
		Scan(&s.Brief, &s.Status, &version, &rule, &criteria, &offer, &warnings, &s.Channels, &approved, &s.Deliveries, &texts)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return s, ErrNotFound
	case err != nil:
		return s, fmt.Errorf("read campaign %d: %w", id, err)
	}
	if version == nil {
		return s, addTexts(&s, texts, audience.Offer{}, now)
	}
	asOf := now
	if s.Status != "draft" && approved != nil {
		asOf = *approved
	}
	reading := audience.Reading{Channels: s.Channels}
	if err := decodeVersion(&reading, rule, criteria, offer, warnings); err != nil {
		return s, fmt.Errorf("campaign %d: %w", id, err)
	}
	if rule != nil {
		if _, problems := segment.Check(reading.Segment); len(problems) > 0 {
			s.RuleProblem = "the rule of the campaign is no longer one the rule language accepts: " + problems[0].String()
		}
	}
	seen := view(reading, asOf)
	if s.RuleProblem != "" {
		seen.Rule, seen.Conditions = "", map[string]string{}
	}
	s.Version, s.Rule, s.Audience = *version, seen.Rule, &seen
	return s, addTexts(&s, texts, reading.Offer, now)
}

// within runs f in a transaction, and commits when f returns no error.
func within(ctx context.Context, db DB, f func(pgx.Tx) error) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		// After a commit this does nothing. It does not end with the caller's
		// context, which may be over by now, and it has a limit of its own.
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(undo)
	}()
	if err := f(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
