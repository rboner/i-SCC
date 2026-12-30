package metrics

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// The text format of Prometheus, letter by letter.
func TestWrite(t *testing.T) {
	var b strings.Builder
	err := Write(&b, []Metric{
		{Name: "a_total", Type: Counter, Help: "two\nlines and a \\", Samples: []Sample{{Value: 3}}},
		{Name: "b", Type: Gauge, Help: "labels", Samples: []Sample{
			{Labels: []string{"channel", "sms", "why", "a \"b\" \\ c\nd\xff"}, Value: 1.5},
			{Labels: []string{"channel", "email", "why", ""}, Value: 1234567},
		}},
		{Name: "c", Type: Gauge, Help: "nothing"},
	})
	want := `# HELP a_total two\nlines and a \\
# TYPE a_total counter
a_total 3
# HELP b labels
# TYPE b gauge
b{channel="email",why=""} 1.234567e+06
b{channel="sms",why="a \"b\" \\ c\nd?"} 1.5
# HELP c nothing
# TYPE c gauge
`
	if err != nil || b.String() != want {
		t.Errorf("%v\n%s\nwant\n%s", err, b.String(), want)
	}
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errors.New("nobody reads") }

func TestWriteToNobody(t *testing.T) {
	if err := Write(full{}, []Metric{{Name: "a"}}); err == nil {
		t.Error("no error")
	}
}

// What the database says, first with nothing in it and then with a row of
// each kind.
func TestDatabase(t *testing.T) {
	ctx := context.Background()
	conn := testdb.Connect(t, testdb.New(t))
	if err := store.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	look := func() string {
		t.Helper()
		numbers, err := Database(ctx, conn, now)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		if err := Write(&b, numbers); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	has := func(what, text string, lines ...string) {
		t.Helper()
		for _, line := range lines {
			if !strings.Contains(text, line+"\n") {
				t.Errorf("%s: no line %q in\n%s", what, line, text)
			}
		}
	}
	has("an empty system", look(), `scc_deliveries{channel="sms",state="queued"} 0`, `scc_deliveries{channel="email",state="dead"} 0`,
		`scc_deliveries_oldest_due_seconds{channel="sms"} 0`, `scc_channel_paused_seconds{channel="email"} 0`, "scc_outbox_unpublished 0", "scc_outbox_oldest_seconds 0")

	for _, step := range []struct {
		sql  string
		args []any
	}{
		{"insert into campaigns (brief, status) values ('b', 'sending')", nil},
		{"insert into customers (id, last_name, birth_date, language, loyalty_tier, phone) select g, 'Test', '1990-01-01', 'tr', 'standard', '90532111000' || g from generate_series(1, 6) g", nil},
		{`insert into deliveries (campaign_id, customer_id, channel, address, body, state, attempts, next_attempt_at, finished_at, lease_token, lease_until)
		  select 1, id, 'sms', phone, 'x', (array['queued', 'retry_wait', 'retry_wait', 'sending', 'dead', 'sent'])[id], 0,
		         $1::timestamptz - (array[30, 90, -600, 5000, 9000, 9000])[id] * interval '1 second',
		         case when id > 4 then $1::timestamptz end, case when id = 4 then gen_random_uuid() end, case when id = 4 then $1::timestamptz end
		  from customers`, []any{now}},
		// An e-mail that is due later is not overdue.
		{"insert into deliveries (campaign_id, customer_id, channel, address, body, next_attempt_at) values (1, 1, 'email', 'a@example.com', 'x', $1::timestamptz + interval '1 minute')", []any{now}},
		{"update channel_state set paused_until = $1::timestamptz + interval '12 seconds' where channel = 'sms'", []any{now}},
		{"update channel_state set paused_until = $1::timestamptz - interval '12 seconds' where channel = 'email'", []any{now}},
		{`insert into outbox (delivery_id, exchange, routing_key, payload, created_at, published_at)
		  select id, 'x', 'y', '{}', $1::timestamptz - customer_id * interval '10 seconds', case when customer_id > 2 then $1::timestamptz end from deliveries where channel = 'sms'`, []any{now}},
		{`insert into llm_calls (step, model, prompt_version, attempt, stop_reason) values ('audience', 'mock', 'v', 1, 'end_turn'), ('audience', 'mock', 'v', 2, 'end_turn'), ('sms', 'mock', 'v', 1, null)`, nil},
	} {
		if _, err := conn.Exec(ctx, step.sql, step.args...); err != nil {
			t.Fatalf("%s: %v", step.sql, err)
		}
	}
	has("a system at work", look(), `scc_deliveries{channel="sms",state="queued"} 1`, `scc_deliveries{channel="sms",state="retry_wait"} 2`, `scc_deliveries{channel="sms",state="sending"} 1`,
		`scc_deliveries{channel="sms",state="dead"} 1`, `scc_deliveries{channel="sms",state="sent"} 1`, `scc_deliveries{channel="email",state="sent"} 0`,
		// The row that waits longest, and not the one in sending, which the sweeper ends, nor a dead one.
		`scc_deliveries_oldest_due_seconds{channel="sms"} 90`, `scc_deliveries_oldest_due_seconds{channel="email"} 0`,
		`scc_channel_paused_seconds{channel="sms"} 12`, `scc_channel_paused_seconds{channel="email"} 0`,
		"scc_outbox_unpublished 2", "scc_outbox_oldest_seconds 20",
		`scc_llm_calls{model="mock",step="audience",stop_reason="end_turn"} 2`, `scc_llm_calls{model="mock",step="sms",stop_reason=""} 1`)

	over, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Database(over, conn, now); err == nil {
		t.Error("no error without a database")
	}
	var _ pgx.Rows // Querier is what pgx has
}
