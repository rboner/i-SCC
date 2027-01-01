// Package metrics writes the numbers of a process in the text format of
// Prometheus, and reads those that PostgreSQL has.
//
// The format is a few lines of text, so there is no library for it here. The
// numbers of the database are counted when somebody asks for them and are
// kept nowhere: they are the same whichever process answers, and are still
// right after it was started again.
package metrics

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The types of a metric. A counter only goes up while its process lives.
const (
	Gauge   = "gauge"
	Counter = "counter"
)

// Metric is one number for every set of labels.
type Metric struct {
	Name, Help, Type string
	Samples          []Sample
}

// Sample is one number. Labels are pairs of a name and a value.
type Sample struct {
	Labels []string
	Value  float64
}

// ContentType is that of the text format.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

var (
	escapeHelp  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
	escapeValue = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)
)

// Write writes the metrics, the samples of each in the order of their labels.
func Write(w io.Writer, metrics []Metric) error {
	var b strings.Builder
	for _, m := range metrics {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", m.Name, escapeHelp.Replace(m.Help), m.Name, m.Type)
		samples := slices.Clone(m.Samples)
		slices.SortStableFunc(samples, func(a, b Sample) int { return slices.Compare(a.Labels, b.Labels) })
		for _, s := range samples {
			b.WriteString(m.Name)
			for i := 0; i+1 < len(s.Labels); i += 2 {
				b.WriteString(map[bool]string{true: "{", false: ","}[i == 0])
				fmt.Fprintf(&b, `%s="%s"`, s.Labels[i], escapeValue.Replace(strings.ToValidUTF8(s.Labels[i+1], "?")))
			}
			if len(s.Labels) > 1 {
				b.WriteByte('}')
			}
			b.WriteString(" " + strconv.FormatFloat(s.Value, 'g', -1, 64) + "\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// Querier is a pool or a connection.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Database reads the numbers that PostgreSQL has. A channel is always there,
// also with a zero: a line that is missing looks like a system that is not
// watched.
func Database(ctx context.Context, db Querier, now time.Time) ([]Metric, error) {
	out := []Metric{
		{Name: "scc_deliveries", Type: Gauge, Help: "Messages of all campaigns by channel and state. queued, sending and retry_wait are open; sent, failed, dead and skipped are how a message ended."},
		{Name: "scc_deliveries_oldest_due_seconds", Type: Gauge, Help: "For how long the oldest open message has been due. It also grows while a long queue is worked off, while the channel is paused and while the provider is down. When it grows in a channel that is not paused, and scc_provider_answers_total stands still, nobody asks for a message: the broker lost it, or no worker runs."},
		{Name: "scc_channel_paused_seconds", Type: Gauge, Help: "For how long a channel is still paused after a 429, and 0 when it is not."},
		{Name: "scc_outbox_unpublished", Type: Gauge, Help: "Messages that wait in the outbox for the broker."},
		{Name: "scc_outbox_oldest_seconds", Type: Gauge, Help: "For how long the oldest message has waited in the outbox."},
		{Name: "scc_llm_calls", Type: Gauge, Help: "Calls to the model by step and by why the answer ended. The mock is the model mock."},
	}
	for i, sql := range []string{
		`select array['channel', c.channel, 'state', s.state], (select count(*) from deliveries d where d.channel = c.channel and d.state = s.state)::float8
		 from channel_state c cross join unnest(array['queued', 'sending', 'retry_wait', 'sent', 'failed', 'dead', 'skipped']) s(state) where $1::timestamptz is not null`,
		`select array['channel', c.channel], coalesce(extract(epoch from $1::timestamptz - (
		     select min(d.next_attempt_at) from deliveries d where d.channel = c.channel and d.state in ('queued', 'retry_wait') and d.next_attempt_at < $1)), 0)::float8 from channel_state c`,
		`select array['channel', channel], greatest(coalesce(extract(epoch from paused_until - $1::timestamptz), 0), 0)::float8 from channel_state`,
		`select array[]::text[], count(*)::float8 from outbox where published_at is null and $1::timestamptz is not null`,
		`select array[]::text[], greatest(coalesce(extract(epoch from $1::timestamptz - min(created_at)), 0), 0)::float8 from outbox where published_at is null`,
		`select array['model', model, 'step', step, 'stop_reason', coalesce(stop_reason, '')], count(*)::float8 from llm_calls where $1::timestamptz is not null group by model, step, stop_reason`,
	} {
		rows, err := db.Query(ctx, sql, now)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", out[i].Name, err)
		}
		out[i].Samples, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Sample, error) {
			var s Sample
			err := row.Scan(&s.Labels, &s.Value)
			return s, err
		})
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", out[i].Name, err)
		}
	}
	return out, nil
}
