package reconcile

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/provider"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// bench is the database of the application with one campaign that has ended,
// and the record of a provider that agrees with it. A row of each kind:
// sent, sent after a lost answer, failed, skipped, dead with a message in
// the dead letter queue, and dead although the provider had taken it.
type bench struct {
	t           *testing.T
	app, record *pgx.Conn
	depth       map[string]int
}

const (
	sent, replayed, failed = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003"
	skipped, dead, lost    = "00000000-0000-4000-8000-000000000004", "00000000-0000-4000-8000-000000000005", "00000000-0000-4000-8000-000000000006"
)

func start(t *testing.T) *bench {
	t.Helper()
	ctx := context.Background()
	b := &bench{t: t, app: testdb.Connect(t, testdb.New(t)), depth: map[string]int{"sms": 2, "email": 0}}
	if err := store.Migrate(ctx, b.app); err != nil {
		t.Fatal(err)
	}
	address := testdb.New(t)
	pool, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := provider.CreateSchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b.record = testdb.Connect(t, address)

	b.do(b.app, "insert into campaigns (brief, status) values ('b', 'completed'), ('another', 'completed')")
	b.do(b.app, "insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email) select g, 'Test', '1990-01-01', 'tr', 'standard', '90532111000' || g, g || '@example.com' from generate_series(1, 6) g")
	for i, r := range []struct {
		id, channel, state string
		maybe              bool
	}{
		{sent, "email", "sent", false}, {replayed, "sms", "sent", true}, {failed, "sms", "failed", false},
		{skipped, "sms", "skipped", false}, {dead, "sms", "dead", false}, {lost, "sms", "dead", true},
	} {
		b.do(b.app, `insert into deliveries (id, campaign_id, customer_id, channel, address, subject, body, state, maybe_delivered, attempts, attempt_no, next_attempt_at, created_at, finished_at)
		             select $1, 1, id, $3, case $3 when 'sms' then phone else email end, case $3 when 'email' then 'Konu' end, 'Merhaba', $4, $5, 1, 1, now(), now() - interval '1 minute', now() from customers where id = $2`,
			r.id, i+1, r.channel, r.state, r.maybe)
		if r.state == "dead" {
			b.do(b.app, "insert into outbox (delivery_id, exchange, routing_key, payload, published_at) values ($1, 'notifications.dlx', 'dlq.sms', '{\"attempt_no\": 1}', now())", r.id)
		}
	}
	b.accepted(sent, "email", "1@example.com", "Konu", "Merhaba")
	b.accepted(replayed, "sms", "905321110002", "", "Merhaba")
	b.accepted(lost, "sms", "905321110006", "", "Merhaba")
	b.request(replayed, "sms", "905321110002", "replayed")
	b.request(failed, "sms", "905321110003", "permanent_error")
	return b
}

func (b *bench) do(conn *pgx.Conn, sql string, args ...any) {
	b.t.Helper()
	if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
		b.t.Fatalf("%s: %v", sql, err)
	}
}

func (b *bench) accepted(id, channel, address, subject, body string) {
	b.t.Helper()
	b.do(b.record, "insert into accepted_keys (key, channel, address, fingerprint, accepted_at) values ($1, $2, $3, $4, now())", id, channel, address, provider.Fingerprint(channel, address, subject, body))
	b.request(id, channel, address, "accepted")
}

func (b *bench) request(id, channel, address, result string) {
	b.t.Helper()
	b.requestAt(-10*time.Second, id, channel, address, result)
}

// requestAt is a request that arrived some time from now. The campaign was
// approved a minute ago and has just ended.
func (b *bench) requestAt(from time.Duration, id, channel, address, result string) {
	b.t.Helper()
	b.do(b.record, "insert into requests (arrived_at, channel, key, address, result, status) values ($1, $2, $3, $4, $5, 200)", time.Now().Add(from), channel, id, address, result)
}

func (b *bench) run() (Report, error) {
	return Run(context.Background(), b.app, b.record, func(context.Context) (map[string]int, error) { return b.depth, nil }, 1)
}

func TestTwoRecordsThatAgree(t *testing.T) {
	b := start(t)
	r, err := b.run()
	if err != nil || !r.OK() || len(r.Checks) != 7 {
		t.Fatalf("%+v, %v", r, err)
	}
	if r.States["sent"] != 2 || r.States["dead"] != 2 || r.States["failed"] != 1 || r.States["skipped"] != 1 {
		t.Errorf("the states: %v", r.States)
	}
	if r.Busiest["sms"] != 4 || r.Busiest["email"] != 1 {
		t.Errorf("the busiest second: %v", r.Busiest)
	}
	if n, err := Open(context.Background(), b.app, 1); err != nil || n != 0 {
		t.Errorf("%d open rows, %v", n, err)
	}
	for _, id := range []int64{2, 999} {
		if _, err := Open(context.Background(), b.app, id); !errors.Is(err, ErrNoCampaign) {
			t.Errorf("campaign %d, which sent nothing: %v", id, err)
		}
	}
}

// Each difference is found by its own check, with the row it is about, and
// by no other.
func TestADifferenceIsFound(t *testing.T) {
	for what, c := range map[string]struct {
		change func(b *bench)
		check  int
		says   string
	}{
		"a row that has not ended": {func(b *bench) {
			b.do(b.app, "update deliveries set state = 'queued', finished_at = null where id = $1", failed)
		}, 0, failed + " is queued"},
		"sent, and the provider knows nothing": {func(b *bench) { b.do(b.record, "delete from accepted_keys where key = $1", sent) }, 1, sent + " is not in the record"},
		"sent with other words":                {func(b *bench) { b.do(b.app, "update deliveries set body = 'Selam' where id = $1", sent) }, 1, sent + " was accepted with other words"},
		"sent with another subject":            {func(b *bench) { b.do(b.app, "update deliveries set subject = 'Selam' where id = $1", sent) }, 1, sent + " was accepted with other words"},
		"accepted, and it failed here":         {func(b *bench) { b.accepted(failed, "sms", "905321110003", "", "Merhaba") }, 2, failed + " is failed and was accepted"},
		"accepted, and the mark is missing":    {func(b *bench) { b.do(b.app, "update deliveries set maybe_delivered = false where id = $1", lost) }, 2, lost + " is dead and was accepted"},
		// The provider took the message of one row for the address of another.
		"an address that got two": {func(b *bench) { b.do(b.record, "update requests set address = '905321110002' where key = $1", lost) }, 3, replayed + " and " + lost},
		"a message that never left": {func(b *bench) {
			b.do(b.app, "insert into outbox (delivery_id, exchange, routing_key, payload) values ($1, 'notifications', 'send.sms', '{}')", skipped)
		}, 4, skipped + " waits for send.sms"},
		"a dead letter that is gone": {func(b *bench) { b.depth["sms"] = 1 }, 5, "dlq.sms has 1 messages for 2 dead rows"},
		// Accepted under a key that is no row here: a repeat that did not
		// keep its key, a message by hand, and an id in another spelling,
		// which is another message to the provider.
		"a second message under another key": {func(b *bench) { b.request("by-hand", "sms", "905321110002", "accepted") }, 6, `"by-hand" was accepted for an address of the campaign by "sms"`},
		"a message to somebody else":         {func(b *bench) { b.request("99999999-0000-4000-8000-000000000001", "sms", "905329999999", "accepted") }, 6, `99999999-0000-4000-8000-000000000001" was accepted for another address`},
		"an id in another spelling":          {func(b *bench) { b.request("{"+sent+"}", "email", "1@example.com", "accepted") }, 6, `"{` + sent + `}" was accepted for an address of the campaign`},
		"a key that would forge the report":  {func(b *bench) { b.request("x\n  ok     everything", "sms", "a", "accepted") }, 6, `"x\n  ok     everything" was accepted`},
	} {
		b := start(t)
		c.change(b)
		r, err := b.run()
		if err != nil || r.OK() {
			t.Errorf("%s: %+v, %v; want a difference", what, r, err)
			continue
		}
		for i, check := range r.Checks {
			if found := strings.Join(check.Wrong, "\n"); (i == c.check) != (found != "") || i == c.check && !strings.Contains(found, c.says) {
				t.Errorf("%s: the check %q found %q", what, check.What, found)
			}
		}
	}
}

// What is no difference: a dead letter whose message still waits to be
// published or comes from before a redrive, a repeat that waits for its time,
// more messages in the queue than dead rows, and rows of another campaign.
func TestWhatIsNoDifference(t *testing.T) {
	b := start(t)
	b.do(b.app, "update outbox set published_at = null, deliver_at = now() + interval '1 hour' where delivery_id = $1", dead)
	b.do(b.app, "update deliveries set attempt_no = 7 where id = $1", lost)
	b.depth["sms"] = 0
	b.do(b.app, "insert into deliveries (id, campaign_id, customer_id, channel, address, body, next_attempt_at) values ('00000000-0000-4000-8000-000000000009', 2, 1, 'sms', '905321110001', 'x', now())")
	if r, err := b.run(); err != nil || !r.OK() {
		t.Errorf("%+v, %v", r, err)
	}
	b.depth["sms"] = 50
	if r, err := b.run(); err != nil || !r.OK() {
		t.Errorf("with old messages in the queue: %+v, %v", r, err)
	}
	// What the provider took for a row of the other campaign, for an address
	// that this one has too, and what it took before and after this one.
	b.do(b.app, "insert into deliveries (id, campaign_id, customer_id, channel, address, body, next_attempt_at) values ('00000000-0000-4000-8000-00000000000a', 2, 2, 'sms', '905321110002', 'x', now())")
	b.request("00000000-0000-4000-8000-00000000000a", "sms", "905321110002", "accepted")
	b.requestAt(-time.Hour, "before", "sms", "905321110002", "accepted")
	b.requestAt(time.Hour, "after", "sms", "905321110002", "accepted")
	// And what it refused, under whatever key.
	for _, result := range []string{"outage", "rate_limited", "permanent_error", "replayed"} {
		b.request("no message", "sms", "905321110002", result)
	}
	if r, err := b.run(); err != nil || !r.OK() {
		t.Errorf("with messages that are not of this campaign: %+v, %v", r, err)
	}
}

// A second ends just before the moment a second after its start, on each
// channel by itself, and only the time of the campaign counts.
func TestTheBusiestSecond(t *testing.T) {
	b := start(t)
	b.do(b.record, "delete from requests")
	at := time.Now().Add(-30 * time.Second).Truncate(time.Second)
	for _, r := range []struct {
		channel string
		after   time.Duration
	}{
		{"sms", 0}, {"sms", 400 * time.Millisecond}, {"sms", 999999 * time.Microsecond}, {"sms", time.Second}, {"sms", 5 * time.Second},
		{"email", 100 * time.Millisecond}, {"email", 200 * time.Millisecond}, {"sms", -time.Hour}, {"sms", -time.Hour}, {"sms", -time.Hour}, {"sms", -time.Hour},
	} {
		b.do(b.record, "insert into requests (arrived_at, channel, key, address, result, status) values ($1, $2, 'k', 'a', 'outage', 503)", at.Add(r.after), r.channel)
	}
	r, err := b.run()
	if err != nil || r.Busiest["sms"] != 3 || r.Busiest["email"] != 2 {
		t.Errorf("%v, %v; want 3 SMS and 2 e-mails in one second", r.Busiest, err)
	}
}

func TestARunThatCannotRead(t *testing.T) {
	b := start(t)
	broken := errors.New("no broker")
	if _, err := Run(context.Background(), b.app, b.record, func(context.Context) (map[string]int, error) { return nil, broken }, 1); !errors.Is(err, broken) {
		t.Errorf("without a broker: %v", err)
	}
	over, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Run(over, b.app, b.record, nil, 1); err == nil {
		t.Error("no error without a database")
	}
	if !(Report{Checks: []Check{{What: "x"}}}).OK() || (Report{Checks: []Check{{What: "x"}, {Wrong: []string{"y"}}}}).OK() {
		t.Error("OK does not say whether every check holds")
	}
}
