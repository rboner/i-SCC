// Package reconcile compares what the application says about a campaign with
// what the provider wrote down, once the campaign has no open row. It reads
// and changes nothing, on neither side.
//
// It is the one place next to the mock itself that reads the provider's
// record. The sending code knows the provider by its contract only.
package reconcile

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/provider"
)

// Limit is how many requests the provider takes in any second on a channel.
const Limit = 100

// DB is a pool or a connection.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Check is one thing that has to be true.
type Check struct {
	What string
	// Wrong are the cases in which it is not, by the id of the delivery, or
	// by the key when the provider has a message that no delivery stands for.
	Wrong []string
}

// Report is what came of a comparison.
type Report struct {
	// States has how many rows are in each final state.
	States map[string]int
	// Checks are in the order of section 12 of the plan, and one more.
	Checks []Check
	// Busiest is, for each channel, the most requests that reached the
	// provider within one second while the campaign was sent, those of other
	// campaigns too. It is told and not judged: with more than Limit the
	// provider says 429, and the messages wait.
	Busiest map[string]int
}

// OK says whether every check holds.
func (r Report) OK() bool {
	return !slices.ContainsFunc(r.Checks, func(c Check) bool { return len(c.Wrong) > 0 })
}

// ErrNoCampaign says that nothing was sent under this number.
var ErrNoCampaign = errors.New("no campaign with this number was sent")

// Open returns how many rows of a campaign are not in a final state. While
// there are some, a comparison would find differences that are none.
func Open(ctx context.Context, app DB, campaign int64) (open int, err error) {
	var all int
	err = app.QueryRow(ctx, "select count(*) filter (where finished_at is null), count(*) from deliveries where campaign_id = $1", campaign).Scan(&open, &all)
	switch {
	case err != nil:
		return 0, fmt.Errorf("count the open rows of campaign %d: %w", campaign, err)
	case all == 0:
		return 0, ErrNoCampaign
	}
	return open, nil
}

type row struct {
	id, channel, address, subject, body, state string
	maybe                                      bool
}

// Run compares. depths returns how many messages each dead letter queue has.
func Run(ctx context.Context, app, record DB, depths func(context.Context) (map[string]int, error), campaign int64) (Report, error) {
	r := Report{States: map[string]int{}, Busiest: map[string]int{}}
	rows, err := readRows(ctx, app, campaign)
	if err != nil {
		return r, err
	}
	ids := make([]string, len(rows))
	for i, d := range rows {
		ids[i] = d.id
		r.States[d.state]++
	}
	accepted, err := readAccepted(ctx, record, ids)
	if err != nil {
		return r, err
	}
	final, recorded, known := compare(rows, accepted)
	once, err := onlyOnce(ctx, record, ids)
	if err != nil {
		return r, err
	}
	var from, to time.Time
	if err := app.QueryRow(ctx, "select min(created_at), max(coalesce(finished_at, now())) from deliveries where campaign_id = $1", campaign).Scan(&from, &to); err != nil {
		return r, fmt.Errorf("read when campaign %d was sent: %w", campaign, err)
	}
	foreign, err := strangers(ctx, app, record, rows, ids, from, to)
	if err != nil {
		return r, err
	}
	if err := busiest(ctx, record, from, to, r.Busiest); err != nil {
		return r, err
	}
	outbox, err := emptyOutbox(ctx, app, campaign)
	if err != nil {
		return r, err
	}
	letters, err := deadLetters(ctx, app, depths)
	if err != nil {
		return r, err
	}
	r.Checks = []Check{final, recorded, known, once, outbox, letters, foreign}
	return r, nil
}

func readRows(ctx context.Context, app DB, campaign int64) ([]row, error) {
	rows, err := collect(ctx, app, func(c pgx.CollectableRow) (row, error) {
		var d row
		err := c.Scan(&d.id, &d.channel, &d.address, &d.subject, &d.body, &d.state, &d.maybe)
		return d, err
	}, "select id::text, channel, address, coalesce(subject, ''), body, state, maybe_delivered from deliveries where campaign_id = $1 order by id", campaign)
	if err != nil {
		return nil, fmt.Errorf("read the rows of campaign %d: %w", campaign, err)
	}
	return rows, nil
}

// readAccepted returns what the provider took under each key, as the
// fingerprint of the message.
func readAccepted(ctx context.Context, record DB, ids []string) (map[string]string, error) {
	type taken struct{ Key, Fingerprint string }
	list, err := collect(ctx, record, pgx.RowToStructByPos[taken], "select key, fingerprint from accepted_keys where key = any($1)", ids)
	if err != nil {
		return nil, fmt.Errorf("read what the provider accepted: %w", err)
	}
	accepted := map[string]string{}
	for _, t := range list {
		accepted[t.Key] = t.Fingerprint
	}
	return accepted, nil
}

// compare holds the rows of a campaign against what the provider accepted.
func compare(rows []row, accepted map[string]string) (final, recorded, known Check) {
	final.What = "every planned message has ended: sent, failed, dead or skipped"
	recorded.What = "every message that is sent was accepted by the provider, with the same words to the same address"
	known.What = "every message the provider accepted is sent here, or marked as one that may have arrived"
	for _, d := range rows {
		if !slices.Contains([]string{delivery.Sent, delivery.Failed, delivery.Dead, delivery.Skipped}, d.state) {
			final.Wrong = append(final.Wrong, d.id+" is "+d.state)
		}
		fingerprint, took := accepted[d.id]
		switch {
		case d.state == delivery.Sent && !took:
			recorded.Wrong = append(recorded.Wrong, d.id+" is not in the record")
		case d.state == delivery.Sent && fingerprint != provider.Fingerprint(d.channel, d.address, d.subject, d.body):
			recorded.Wrong = append(recorded.Wrong, d.id+" was accepted with other words, or for another address")
		case d.state != delivery.Sent && took && !d.maybe:
			known.Wrong = append(known.Wrong, d.id+" is "+d.state+" and was accepted")
		}
	}
	return final, recorded, known
}

func onlyOnce(ctx context.Context, record DB, ids []string) (Check, error) {
	once := Check{What: "no address got more than one message of the campaign on a channel"}
	var err error
	if once.Wrong, err = collect(ctx, record, pgx.RowTo[string],
		`select string_agg(key, ' and ' order by id) from requests where key = any($1) and result = 'accepted' group by channel, address having count(*) > 1`, ids); err != nil {
		return once, fmt.Errorf("read who got a message twice: %w", err)
	}
	return once, nil
}

func emptyOutbox(ctx context.Context, app DB, campaign int64) (Check, error) {
	outbox := Check{What: "no message of the campaign that is due waits in the outbox"}
	var err error
	if outbox.Wrong, err = collect(ctx, app, pgx.RowTo[string],
		`select o.delivery_id::text || ' waits for ' || o.routing_key from outbox o join deliveries d on d.id = o.delivery_id
		 where d.campaign_id = $1 and o.published_at is null and coalesce(o.deliver_at, o.created_at) <= now() order by o.id`, campaign); err != nil {
		return outbox, fmt.Errorf("look into the outbox: %w", err)
	}
	return outbox, nil
}

// busiest finds the busiest second of each channel at the provider in the
// time of a campaign.
func busiest(ctx context.Context, record DB, from, to time.Time, into map[string]int) error {
	type most struct {
		channel string
		n       int
	}
	// A second is everything from a moment to just before the moment a second
	// later, as the provider counts it.
	found, err := collect(ctx, record, func(c pgx.CollectableRow) (most, error) {
		var m most
		err := c.Scan(&m.channel, &m.n)
		return m, err
	}, `select channel, max(n) from (
	        select channel, count(*) over (partition by channel order by arrived_at range between interval '999999 microseconds' preceding and current row) as n
	        from requests where arrived_at between $1 and $2) s
	    where channel in ('sms', 'email') group by channel`, from, to)
	if err != nil {
		return fmt.Errorf("read the busiest second at the provider: %w", err)
	}
	for _, m := range found {
		into[m.channel] = m.n
	}
	return nil
}

// deadLetters checks that a dead letter queue has a message for every row
// whose message was put into it. The rows are those of all campaigns: the
// queue does not say which is whose. It may have more, from before a redrive.
func deadLetters(ctx context.Context, app DB, depths func(context.Context) (map[string]int, error)) (Check, error) {
	c := Check{What: "each dead letter queue has at least as many messages as there are dead rows whose message went there"}
	depth, err := depths(ctx)
	if err != nil {
		return c, fmt.Errorf("ask for the depth of the dead letter queues: %w", err)
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		var dead int
		if err := app.QueryRow(ctx,
			`select count(*) from deliveries d where d.channel = $1 and d.state = 'dead' and exists (
			     select 1 from outbox o where o.delivery_id = d.id and o.exchange = $2 and o.published_at is not null
			                              and (o.payload ->> 'attempt_no')::int = d.attempt_no)`, channel, broker.DeadLetterExchange).Scan(&dead); err != nil {
			return c, fmt.Errorf("count the dead rows of %s: %w", channel, err)
		}
		if depth[channel] < dead {
			c.Wrong = append(c.Wrong, fmt.Sprintf("%s has %d messages for %d dead rows", broker.DeadLetterQueue(channel), depth[channel], dead))
		}
	}
	return c, nil
}

func collect[T any](ctx context.Context, db DB, read pgx.RowToFunc[T], sql string, args ...any) ([]T, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, read)
}

// strangers checks that every message the provider accepted between the
// approval of the campaign and its last result has a row here, of this
// campaign or of another one. The other checks go by our own ids, so none of
// them sees a message that went out under a key of its own, such as a repeat
// that did not keep its key.
//
// It cannot say which campaign a stranger comes from, and it does not see one
// that came before or after that time: with an open end a message sent by hand
// next week would be a fault of every campaign before it.
func strangers(ctx context.Context, app, record DB, rows []row, ids []string, from, to time.Time) (Check, error) {
	c := Check{What: "every message the provider accepted while the campaign was sent belongs to a row here"}
	type message struct {
		key, channel, address string
		at                    time.Time
	}
	// The record is read first. A row is written before its message can go
	// out, so whatever is in the record has its row by now.
	accepted, err := collect(ctx, record, func(c pgx.CollectableRow) (message, error) {
		var m message
		err := c.Scan(&m.key, &m.channel, &m.address, &m.at)
		return m, err
	}, `select key, channel, address, arrived_at from requests
	    where result = 'accepted' and arrived_at between $1 and $2 and key <> all($3) order by arrived_at, id`, from, to, ids)
	if err != nil || len(accepted) == 0 {
		return c, wrap("read what else the provider accepted", err)
	}
	keys := make([]string, len(accepted))
	for i, m := range accepted {
		keys[i] = m.key
	}
	// As text: a key can be anything, and another spelling of an id is
	// another message to the provider.
	unknown, err := collect(ctx, app, pgx.RowTo[string],
		"select k from unnest($1::text[]) k where not exists (select 1 from deliveries d where d.id::text = k)", keys)
	if err != nil {
		return c, fmt.Errorf("look for the rows of what the provider accepted: %w", err)
	}
	planned := map[string]bool{}
	for _, d := range rows {
		planned[d.channel+" "+d.address] = true
	}
	for _, m := range accepted {
		if !slices.Contains(unknown, m.key) {
			continue
		}
		// The address itself stays in the record, where the key finds it: it
		// is somebody's. The key is quoted, because anybody could write it.
		whose := "another address"
		if planned[m.channel+" "+m.address] {
			whose = "an address of the campaign"
		}
		c.Wrong = append(c.Wrong, fmt.Sprintf("%q was accepted for %s by %q at %s", m.key, whose, m.channel, m.at.UTC().Format(time.RFC3339)))
	}
	return c, nil
}

func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}
