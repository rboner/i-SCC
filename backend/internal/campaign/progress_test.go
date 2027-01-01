package campaign_test

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
)

// How far a campaign has come, with a row of every kind, and what the
// provider did in the last ten seconds.
func TestTheProgressOfACampaign(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	p, err := campaign.ReadProgress(ctx, conn, id, now)
	if err != nil || p.Status != "draft" || len(p.Channels) != 2 || p.Channels[broker.SMS].Planned != 0 || p.Channels[broker.Email].States == nil {
		t.Errorf("a draft: %+v, %v", p, err)
	}
	if _, err := campaign.ReadProgress(ctx, conn, 999, now); !errors.Is(err, campaign.ErrNotFound) {
		t.Errorf("a campaign that does not exist: %v", err)
	}

	do := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	do("update campaigns set status = 'sending' where id = $1", id)
	do("insert into customers (id, last_name, birth_date, language, loyalty_tier, phone) select g, 'T', '1990-01-01', 'tr', 'standard', (905330000000 + g)::text from generate_series(101, 113) g")
	// state, seconds since the last attempt, last error, may have arrived, seconds it has been due
	for i, r := range []struct {
		state, lastError string
		ago, due         int
		maybe            bool
	}{
		{"sent", "", 3, 3, false}, {"sent", "503 outage", 9, 9, true}, {"sent", "", 11, 11, false}, // two of them just now
		{"retry_wait", "503 outage", 2, -5, false}, {"retry_wait", "no connection to the provider: refused", 2, 42, false}, {"dead", "500 x", 9, 9, false}, // the provider fails
		{"retry_wait", "503 outage", 60, -5, false}, {"retry_wait", "429 rate_limited", 2, -5, false}, {"failed", "400 x", 2, 2, false}, // it does not, or not now
		{"retry_wait", "no answer from the provider: EOF", 2, -5, true}, {"dead", "the lease ran out", 60, 60, true}, // may have arrived
		{"queued", "", 0, 7, false}, {"skipped", "no_consent", 0, 0, false},
	} {
		do(`insert into deliveries (campaign_id, customer_id, channel, address, body, state, last_error, maybe_delivered, attempts, last_attempt_at, next_attempt_at, finished_at)
		    values ($1, $2, 'sms', (905330000000 + $2::bigint)::text, 'x', $3::text, nullif($4, ''), $5, 0, $6::timestamptz - $7::int * interval '1 second', $6::timestamptz - $8::int * interval '1 second',
		            case when $3::text in ('sent', 'failed', 'dead', 'skipped') then $6::timestamptz - $7::int * interval '1 second' end)`, id, 101+i, r.state, r.lastError, r.maybe, now, r.ago, r.due)
	}
	until := now.Add(30 * time.Second)
	do("update channel_state set paused_until = case channel when 'sms' then $1::timestamptz else $2::timestamptz end", until, now.Add(-time.Second))
	do("insert into deliveries (campaign_id, customer_id, channel, address, body, next_attempt_at) values ($1, 101, 'email', 'a@example.com', 'x', $2)", id, now)

	// Another campaign goes out at the same time, and none of its rows count.
	next := ready(t, conn)
	do(`insert into deliveries (campaign_id, customer_id, channel, address, body, state, last_error, maybe_delivered, attempts, last_attempt_at, next_attempt_at, finished_at)
	    select $1, customer_id, channel, address, body, state, last_error, maybe_delivered, attempts, last_attempt_at, next_attempt_at - interval '1 hour', finished_at from deliveries where campaign_id = $2`, next, id)

	p, err = campaign.ReadProgress(ctx, conn, id, now)
	if err != nil {
		t.Fatal(err)
	}
	sms, mail := p.Channels[broker.SMS], p.Channels[broker.Email]
	if p.Status != "sending" || !p.At.Equal(now) || sms.Planned != 13 || !maps.Equal(sms.States, map[string]int{"sent": 3, "retry_wait": 5, "dead": 2, "failed": 1, "queued": 1, "skipped": 1}) {
		t.Errorf("%+v, the SMS %+v", p, sms)
	}
	if sms.PerSecond != 0.2 || sms.Failing != 3 || sms.MaybeDelivered != 2 || sms.OldestDueSeconds != 42 || sms.PausedUntil == nil || !sms.PausedUntil.Equal(until) {
		t.Errorf("the SMS: %+v, paused until %v", sms, sms.PausedUntil)
	}
	if mail.Planned != 1 || mail.PausedUntil != nil || mail.PerSecond != 0 || mail.OldestDueSeconds != 0 {
		t.Errorf("the e-mails: %+v", mail)
	}
	// Another campaign counts its own rows.
	if other, err := campaign.ReadProgress(ctx, conn, ready(t, conn), now); err != nil || other.Channels[broker.SMS].Planned != 0 {
		t.Errorf("another campaign: %+v, %v", other, err)
	}
}
