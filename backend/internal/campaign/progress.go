package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// recently is how far back a progress looks for what is happening now.
const recently = 10 * time.Second

// Progress is how far a campaign has come. A page asks for it every second,
// so it holds numbers and no names, and it is one question to PostgreSQL.
type Progress struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
	// At is the moment it was read. A page that gets no new one says so.
	At       time.Time                   `json:"at"`
	Channels map[string]*ChannelProgress `json:"channels"`
}

// ChannelProgress is the part of one channel.
type ChannelProgress struct {
	// Planned is how many messages were approved: the sum of the states.
	Planned int            `json:"planned"`
	States  map[string]int `json:"states"`
	// PerSecond is how many were sent in each of the last ten seconds.
	PerSecond float64 `json:"per_second"`
	// PausedUntil is set while the provider has asked for a break.
	PausedUntil *time.Time `json:"paused_until,omitempty"`
	// Failing is how many messages got an error of the provider in the last
	// ten seconds and are tried again, or were given up.
	Failing int `json:"failing"`
	// MaybeDelivered are messages that are not sent as far as anybody
	// knows, and of which one attempt may have arrived.
	MaybeDelivered int `json:"maybe_delivered"`
	// OldestDueSeconds is for how long the oldest open message has been due.
	OldestDueSeconds int `json:"oldest_due_seconds"`
}

// ReadProgress returns how far a campaign has come.
func ReadProgress(ctx context.Context, db Reader, id int64, now time.Time) (Progress, error) {
	p := Progress{ID: id, At: now, Channels: map[string]*ChannelProgress{}}
	var channels []byte
	err := db.QueryRow(ctx,
		`select c.status, coalesce((
		     select jsonb_object_agg(n.channel, to_jsonb(n) - 'channel')
		     from (select d.channel, count(*) as planned,
		                  count(*) filter (where d.state = 'sent' and d.finished_at > $2::timestamptz - $3::interval) / extract(epoch from $3::interval) as per_second,
		                  count(*) filter (where d.state in ('retry_wait', 'dead') and d.last_attempt_at > $2::timestamptz - $3::interval
		                                     and d.last_error ~ '^(5[0-9][0-9] |no connection to the provider)') as failing,
		                  count(*) filter (where d.maybe_delivered and d.state <> 'sent') as maybe_delivered,
		                  floor(greatest(coalesce(extract(epoch from $2::timestamptz - min(d.next_attempt_at) filter (where d.state in ('queued', 'retry_wait'))), 0), 0))::int as oldest_due_seconds,
		                  (select s.paused_until from channel_state s where s.channel = d.channel and s.paused_until > $2) as paused_until,
		                  (select jsonb_object_agg(s.state, s.n) from (
		                       select e.state, count(*) as n from deliveries e where e.campaign_id = $1 and e.channel = d.channel group by e.state) s) as states
		           from deliveries d where d.campaign_id = $1 group by d.channel) n), '{}')
		 from campaigns c where c.id = $1`, id, now, recently).Scan(&p.Status, &channels)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return p, ErrNotFound
	case err != nil:
		return p, fmt.Errorf("read the progress of campaign %d: %w", id, err)
	}
	if err := json.Unmarshal(channels, &p.Channels); err != nil {
		return p, fmt.Errorf("the progress of campaign %d cannot be read: %w", id, err)
	}
	// Both channels are there, also the one that the campaign does not use:
	// a page has no case for a channel that is missing.
	for _, channel := range []string{broker.SMS, broker.Email} {
		if p.Channels[channel] == nil {
			p.Channels[channel] = &ChannelProgress{States: map[string]int{}}
		}
	}
	return p, nil
}
