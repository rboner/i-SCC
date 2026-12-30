package campaign

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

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
