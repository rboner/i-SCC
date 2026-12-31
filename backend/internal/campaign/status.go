package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Status is a campaign and where its messages are.
type Status struct {
	ID     int64  `json:"id"`
	Brief  string `json:"brief"`
	Status string `json:"status"`
	// Rule is the current rule in words, and empty while there is none, or
	// none that can be told; RuleProblem then says so. Its
	// dates are those of the moment it is read at while the campaign is a
	// draft, and those of the approval afterwards: the rule that was run.
	Rule     string   `json:"rule"`
	Channels []string `json:"channels"`
	// RuleProblem says why Rule is empty although the campaign has a rule:
	// the rule language no longer accepts the one that is stored.
	RuleProblem string `json:"rule_problem,omitempty"`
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
	s := Status{ID: id, Channels: []string{}, Deliveries: map[string]map[string]int{}}
	var rule []byte
	// Every row has the moment of the approval as the time it was made.
	var approved *time.Time
	err := db.QueryRow(ctx,
		`select c.brief, c.status, s.rule, coalesce(s.channels, '{}'),
		        (select min(d.created_at) from deliveries d where d.campaign_id = c.id),
		        coalesce((select jsonb_object_agg(by_channel.channel, by_channel.states)
		                  from (select by_state.channel, jsonb_object_agg(by_state.state, by_state.n) as states
		                        from (select d.channel, d.state, count(*) as n from deliveries d
		                              where d.campaign_id = c.id group by d.channel, d.state) by_state
		                        group by by_state.channel) by_channel), '{}')
		 from campaigns c
		 left join segment_versions s on s.id = c.current_segment_version_id where c.id = $1`, id).
		Scan(&s.Brief, &s.Status, &rule, &s.Channels, &approved, &s.Deliveries)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return s, ErrNotFound
	case err != nil:
		return s, fmt.Errorf("read campaign %d: %w", id, err)
	}
	if rule != nil {
		var stored segment.Segment
		if err := json.Unmarshal(rule, &stored); err != nil {
			return s, fmt.Errorf("the stored rule of campaign %d cannot be read: %w", id, err)
		}
		asOf := now
		if s.Status != "draft" && approved != nil {
			asOf = *approved
		}
		if checked, problems := segment.Check(stored); len(problems) == 0 {
			s.Rule = segment.Sentence(checked, asOf)
		} else {
			s.RuleProblem = "the rule of the campaign is no longer one the rule language accepts: " + problems[0].String()
		}
	}
	return s, nil
}
