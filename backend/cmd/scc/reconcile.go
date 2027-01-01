package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/reconcile"
)

// How long a reconciliation waits for the campaign to end, and for what is
// on its way when it has: a dead letter leaves the outbox after its row is
// dead. A test makes them shorter.
var (
	endWait    = 30 * time.Second
	settleWait = 10 * time.Second
)

// reconcileCampaign compares a campaign with the record of the provider, and
// fails when they do not agree.
func reconcileCampaign(ctx context.Context, getenv func(string) string, out io.Writer, args []string) error {
	id, err := campaignNumber(args, 1)
	if err != nil {
		return err
	}
	recordURL, err := setting(getenv, "PROVIDER_RECORD_URL")
	if err != nil {
		return err
	}
	amqpURL, err := setting(getenv, "AMQP_URL")
	if err != nil {
		return err
	}
	return withDatabase(ctx, getenv, func(app *pgx.Conn) error {
		record, err := pgx.Connect(ctx, recordURL)
		if err != nil {
			return fmt.Errorf("connect to the record of the provider: %w", err)
		}
		defer func() { _ = record.Close(context.WithoutCancel(ctx)) }()
		if err := untilItEnds(ctx, app, id); err != nil {
			return err
		}
		report, err := settled(ctx, app, record, amqpURL, id)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(out, describe(id, report)); err != nil {
			return err
		}
		if !report.OK() {
			return fmt.Errorf("campaign %d and the record of the provider do not agree", id)
		}
		return nil
	})
}

// untilItEnds waits until a campaign has no open message any more.
func untilItEnds(ctx context.Context, app *pgx.Conn, id int64) error {
	for deadline := time.Now().Add(endWait); ; {
		open, err := reconcile.Open(ctx, app, id)
		if err != nil {
			return fmt.Errorf("campaign %d: %w", id, err)
		}
		if open == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("campaign %d still has %d open messages, and only one that has ended can be compared", id, open)
		}
		if err := pause(ctx, time.Second); err != nil {
			return err
		}
	}
}

// settled compares until everything agrees, or until settleWait is over.
func settled(ctx context.Context, app, record *pgx.Conn, amqpURL string, id int64) (reconcile.Report, error) {
	depths := func(ctx context.Context) (map[string]int, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return deadLetters(ctx, amqpURL)
	}
	for deadline := time.Now().Add(settleWait); ; {
		report, err := reconcile.Run(ctx, app, record, depths, id)
		if err != nil || report.OK() || time.Now().After(deadline) {
			return report, err
		}
		if err := pause(ctx, time.Second); err != nil {
			return report, err
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func describe(id int64, r reconcile.Report) string {
	var b strings.Builder
	total, states := 0, []string{}
	for _, state := range slices.Sorted(maps.Keys(r.States)) {
		total += r.States[state]
		states = append(states, fmt.Sprintf("%d %s", r.States[state], state))
	}
	fmt.Fprintf(&b, "reconcile: campaign %d planned %d messages: %s\n", id, total, strings.Join(states, ", "))
	for _, c := range r.Checks {
		if len(c.Wrong) == 0 {
			fmt.Fprintf(&b, "  ok     %s\n", c.What)
			continue
		}
		fmt.Fprintf(&b, "  WRONG  %s\n", c.What)
		for i, w := range c.Wrong {
			if i == 10 {
				fmt.Fprintf(&b, "           and %d more\n", len(c.Wrong)-i)
				break
			}
			fmt.Fprintf(&b, "           %s\n", w)
		}
	}
	for _, channel := range slices.Sorted(maps.Keys(r.Busiest)) {
		warning := ""
		if r.Busiest[channel] > reconcile.Limit {
			warning = fmt.Sprintf(", more than the %d it takes", reconcile.Limit)
		}
		fmt.Fprintf(&b, "  busiest second at the provider for %s: %d requests%s\n", channel, r.Busiest[channel], warning)
	}
	return b.String()
}
