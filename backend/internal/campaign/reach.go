package campaign

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Reach is how many people the current audience of a campaign has.
type Reach struct {
	// Version is the version of the audience that was counted.
	Version int64 `json:"version"`
	// Matched is how many customers the rule selects, and Customers how many
	// there are.
	Matched   int `json:"matched"`
	Customers int `json:"customers"`
	// Everyone says that this is every customer or nearly, whatever the rule
	// looks like. The request for the review then has to say that it is meant.
	Everyone bool              `json:"everyone"`
	Channels map[string]Counts `json:"channels"`
	// Conditions has a number for each condition of the rule, by its id.
	Conditions map[string]ConditionReach `json:"conditions"`
}

// ConditionReach is what one condition does to the audience.
type ConditionReach struct {
	// People is, when all conditions have to hold, how many more there
	// would be without this one, and when any of them is enough, how many
	// are there because of this one alone.
	People int `json:"people"`
	// Note says in Turkish when that is nobody or nearly everybody.
	Note string `json:"note,omitempty"`
}

// ReadReach counts the audience of a campaign as of now. The numbers are for
// whoever looks at the rule; what goes out is worked out by a review.
func ReadReach(ctx context.Context, db DB, id int64, now time.Time) (Reach, error) {
	r := Reach{Channels: map[string]Counts{}, Conditions: map[string]ConditionReach{}}
	err := within(ctx, db, func(tx pgx.Tx) error {
		var brief string
		switch err := tx.QueryRow(ctx, "select brief from campaigns where id = $1", id).Scan(&brief); {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return fmt.Errorf("read campaign %d: %w", id, err)
		}
		reading, version, err := currentReading(ctx, tx, id, brief)
		if err != nil {
			return err
		}
		if version == 0 || reading.Segment.Scope == segment.Filtered && reading.Segment.Rule == nil {
			return invalid("the campaign has no audience yet")
		}
		if _, problems := segment.Check(reading.Segment); len(problems) > 0 {
			return invalid("the rule of the campaign is no longer one the rule language accepts: %s", problems[0])
		}
		people := func(s segment.Segment) ([]int64, error) {
			ids, err := segment.Audience(ctx, tx, s, now)
			if err != nil {
				return nil, fmt.Errorf("work out the audience of campaign %d: %w", id, err)
			}
			return ids, nil
		}
		r.Version = version
		ids, err := people(reading.Segment)
		if err != nil {
			return err
		}
		r.Matched = len(ids)
		if r.Customers, err = customers(ctx, tx); err != nil {
			return err
		}
		r.Everyone = nearlyEveryone(reading.Segment.Scope, r.Matched, r.Customers)
		for _, channel := range reading.Channels {
			if r.Channels[channel], _, err = reach(ctx, tx, channel, ids); err != nil {
				return fmt.Errorf("work out who of campaign %d can be reached by %s: %w", id, channel, err)
			}
		}
		return r.countWithout(reading.Segment.Rule, people)
	})
	return r, err
}

// countWithout works out, for each condition of a rule, how many people the rule
// would have without it.
func (r *Reach) countWithout(rule *segment.Rule, people func(segment.Segment) ([]int64, error)) error {
	if rule == nil {
		return nil
	}
	for i, c := range rule.Conditions {
		// Without its only condition a rule is every customer.
		without := segment.Segment{Scope: segment.Everyone}
		if len(rule.Conditions) > 1 {
			without = segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: rule.Match, Conditions: slices.Delete(slices.Clone(rule.Conditions), i, i+1)}}
		}
		others, err := people(without)
		if err != nil {
			return err
		}
		r.Conditions[c.ID] = conditionReach(r.Matched, len(others), len(rule.Conditions) > 1 && rule.Match == segment.Any)
	}
	return nil
}

// conditionReach compares an audience with the one without a condition.
func conditionReach(with, without int, any bool) ConditionReach {
	most := func(part, whole int) bool { return whole > 0 && 100*part >= 95*whole }
	if any {
		c := ConditionReach{People: with - without}
		switch {
		case c.People == 0:
			c.Note = "Bu koşulla kitleye kimse eklenmiyor."
		case most(c.People, with):
			c.Note = "Kitlenin neredeyse tamamı yalnızca bu koşuldan geliyor."
		}
		return c
	}
	c := ConditionReach{People: without - with}
	switch {
	case c.People == 0:
		c.Note = "Bu koşul kimseyi elemiyor."
	case most(c.People, without):
		c.Note = "Bu koşul neredeyse herkesi eliyor."
	}
	return c
}

// Entry is a campaign in the list of all.
type Entry struct {
	ID        int64     `json:"id"`
	Brief     string    `json:"brief"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	// Planned is how many messages were approved.
	Planned int `json:"planned"`
}

// Querier is a pool or a connection.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// List returns the newest campaigns, a hundred at most.
func List(ctx context.Context, db Querier) ([]Entry, error) {
	rows, err := db.Query(ctx,
		`select c.id, c.brief, c.status, c.created_at, (select count(*) from deliveries d where d.campaign_id = c.id)
		 from campaigns c order by c.id desc limit 100`)
	if err != nil {
		return nil, fmt.Errorf("list the campaigns: %w", err)
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Entry, error) {
		var e Entry
		err := row.Scan(&e.ID, &e.Brief, &e.Status, &e.CreatedAt, &e.Planned)
		return e, err
	})
	if err != nil {
		return nil, fmt.Errorf("list the campaigns: %w", err)
	}
	return all, nil
}
