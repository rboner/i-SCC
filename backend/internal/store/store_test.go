package store

// These tests run against a real PostgreSQL, the one `make test` starts.

import (
	"context"
	"errors"
	"io/fs"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// PostgreSQL's codes for the two kinds of refusal these tests expect.
const (
	checkViolation  = "23514"
	uniqueViolation = "23505"
)

// openEmpty returns a connection to a new, empty database that belongs to this
// test alone.
func openEmpty(t *testing.T) *pgx.Conn {
	t.Helper()
	return testdb.Connect(t, testdb.New(t))
}

// openMigrated returns a connection to a database with the full schema.
func openMigrated(t *testing.T) *pgx.Conn {
	t.Helper()
	conn := openEmpty(t)
	if err := Migrate(context.Background(), conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return conn
}

func exec(t *testing.T, conn *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// names returns the one text column of a query, sorted.
func names(t *testing.T, conn *pgx.Conn, sql string) []string {
	t.Helper()
	rows, err := conn.Query(context.Background(), sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	sort.Strings(out)
	return out
}

// refused runs a statement that the database has to refuse with the given code.
func refused(t *testing.T, conn *pgx.Conn, code, what, sql string, args ...any) {
	t.Helper()
	_, err := conn.Exec(context.Background(), sql, args...)
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		t.Errorf("%s: the database accepted it", what)
	case !errors.As(err, &pgErr):
		t.Errorf("%s: %v, want a refusal by the database", what, err)
	case pgErr.Code != code:
		t.Errorf("%s: refused with %s (%s), want %s", what, pgErr.Code, pgErr.Message, code)
	}
}

func TestMigrateCreatesTheSchemaAndCanRunAgain(t *testing.T) {
	ctx := context.Background()
	conn := openEmpty(t)

	if err := Migrate(ctx, conn); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	got := names(t, conn, "select table_name from information_schema.tables where table_schema = 'public'")
	want := []string{
		"campaigns", "channel_consents", "channel_reach", "channel_state", "content_versions", "customer_events",
		"customers", "deliveries", "llm_calls", "outbox", "reviews", "schema_migrations", "segment_versions",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("tables and views after Migrate:\n got %v\nwant %v", got, want)
	}

	if err := Migrate(ctx, conn); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	files, err := embedded.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	var recorded int
	if err := conn.QueryRow(ctx, "select count(*) from schema_migrations").Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded != len(files) {
		t.Fatalf("schema_migrations has %d rows after two runs, want %d, one per file", recorded, len(files))
	}
}

func file(sql string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(sql)} }

func TestMigrateRefusesAPastThatDoesNotMatch(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		first  fstest.MapFS
		second fstest.MapFS
		want   string
	}{
		{
			name:   "an applied file was changed",
			first:  fstest.MapFS{"0001_a.sql": file("create table a (id int);")},
			second: fstest.MapFS{"0001_a.sql": file("create table a (id bigint);")},
			want:   "was changed after it was applied",
		},
		{
			name:   "an applied file is gone",
			first:  fstest.MapFS{"0001_a.sql": file("create table a (id int);")},
			second: fstest.MapFS{"0002_b.sql": file("create table b (id int);")},
			want:   "is not in this build",
		},
		{
			name:  "a new file sorts before an applied one",
			first: fstest.MapFS{"0002_b.sql": file("create table b (id int);")},
			second: fstest.MapFS{
				"0001_a.sql": file("create table a (id int);"),
				"0002_b.sql": file("create table b (id int);"),
			},
			want: "sorts before",
		},
		{
			name:  "a changed file is told before a new one that comes too early",
			first: fstest.MapFS{"0002_b.sql": file("create table b (id int);")},
			second: fstest.MapFS{
				"0001_a.sql": file("create table a (id int);"),
				"0002_b.sql": file("create table b (id bigint);"),
			},
			want: "0002_b.sql was changed after it was applied",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			conn := openEmpty(t)
			if err := migrate(ctx, conn, c.first); err != nil {
				t.Fatalf("first run: %v", err)
			}
			err := migrate(ctx, conn, c.second)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("second run: %v, want an error that says %q", err, c.want)
			}
		})
	}
}

func TestAMigrationThatFailsLeavesNothingBehind(t *testing.T) {
	ctx := context.Background()
	conn := openEmpty(t)

	// The second statement fails after the first one has created a table.
	broken := fstest.MapFS{"0001_a.sql": file("create table half (id int); create table half (id int);")}
	if err := migrate(ctx, conn, broken); err == nil {
		t.Fatal("a file with a failing statement was applied without an error")
	}
	if got := names(t, conn, "select table_name from information_schema.tables where table_schema = 'public' and table_name = 'half'"); len(got) != 0 {
		t.Fatal("the table of the first statement is still there")
	}
	if got := names(t, conn, "select name from schema_migrations"); len(got) != 0 {
		t.Fatalf("schema_migrations records %v", got)
	}

	// The lock was released and nothing is half done: the corrected file goes in.
	fixed := fstest.MapFS{"0001_a.sql": file("create table half (id int);")}
	if err := migrate(ctx, conn, fixed); err != nil {
		t.Fatalf("the corrected file: %v", err)
	}
}

// A file and its line in schema_migrations go in together or not at all.
// Otherwise a file could be applied without being recorded, and the next
// start would apply it a second time.
func TestAMigrationThatCannotBeRecordedIsNotApplied(t *testing.T) {
	ctx := context.Background()
	conn := openEmpty(t)

	// Every statement of this file succeeds, and the last one makes the
	// recording fail: it removes the table the record goes into.
	unrecordable := fstest.MapFS{"0001_a.sql": file("create table applied (id int); drop table schema_migrations;")}
	if err := migrate(ctx, conn, unrecordable); err == nil {
		t.Fatal("a file that cannot be recorded was applied without an error")
	}
	got := names(t, conn, "select table_name from information_schema.tables where table_schema = 'public'")
	if strings.Join(got, " ") != "schema_migrations" {
		t.Fatalf("tables after the failed file: %v, want only schema_migrations", got)
	}
}

func TestChannelReachSaysWhoCanBeReachedAndWhyNot(t *testing.T) {
	conn := openMigrated(t)
	const customer = "insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email) values ($1, 'Test', '1990-01-01', 'tr', 'none', $2, $3)"
	exec(t, conn, customer, 1, "905321110001", "one@example.com")
	exec(t, conn, customer, 2, nil, "two@example.com")
	exec(t, conn, customer, 3, "905321110003", "three@example.com")
	// Customer 4 shares the phone of customer 1.
	exec(t, conn, customer, 4, "905321110001", nil)

	const consent = "insert into channel_consents (channel, address, allowed) values ($1, $2, $3)"
	exec(t, conn, consent, "sms", "905321110001", true)
	exec(t, conn, consent, "email", "one@example.com", true)
	exec(t, conn, consent, "email", "two@example.com", true)
	exec(t, conn, consent, "sms", "905321110003", false)
	// three@example.com has no consent row at all.

	want := []string{
		"1 email one@example.com reachable",
		"1 sms 905321110001 reachable",
		"2 email two@example.com reachable",
		"2 sms - no_address",
		"3 email three@example.com no_consent",
		"3 sms 905321110003 no_consent",
		"4 email - no_address",
		// Consent belongs to the address, so the shared phone is reachable for both.
		"4 sms 905321110001 reachable",
	}
	got := names(t, conn, `
		select customer_id || ' ' || channel || ' ' || coalesce(address, '-') || ' ' || coalesce(unreachable_reason, 'reachable')
		from channel_reach`)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("channel_reach:\n got %q\nwant %q", got, want)
	}
}

func TestACampaignHasAtMostOneApprovedReview(t *testing.T) {
	conn := openMigrated(t)
	exec(t, conn, "insert into campaigns (brief) values ('brief')")
	exec(t, conn, `insert into segment_versions (campaign_id, brief_hash, channels, criteria, offer, origin, schema_version, catalog_version)
		values (1, 'hash', '{sms}', '[]', '{}', 'human', '1', '1')`)
	const review = `insert into reviews (campaign_id, segment_version_id, as_of, fingerprint, recipients, counts, expires_at)
		values (1, 1, now(), $1, '[]', '{}', now() + interval '30 minutes')`
	exec(t, conn, review, "first")
	exec(t, conn, review, "second")

	// Any number of open reviews, one approval.
	exec(t, conn, "update reviews set approved_at = now() where fingerprint = 'first'")
	refused(t, conn, uniqueViolation, "a second approved review for the same campaign",
		"update reviews set approved_at = now() where fingerprint = 'second'")
}

func TestTheDatabaseRefusesWhatTheCodeMustNotWrite(t *testing.T) {
	conn := openMigrated(t)

	// A valid row of each kind goes in first. So a refusal below is about the
	// one thing that differs, not about the rest of the statement.
	const customer = "insert into customers (id, last_name, birth_date, language, loyalty_tier, phone, email) values ($1, 'Test', '1990-01-01', 'tr', 'none', $2, $3)"
	const consent = "insert into channel_consents (channel, address, allowed) values ($1, $2, true)"
	const spend = "insert into customers (id, last_name, birth_date, language, loyalty_tier, lifetime_spend_try) values ($1, 'Test', '1990-01-01', 'tr', 'none', $2)"
	const event = "insert into customer_events (customer_id, type, occurred_at) values (1, $1, now())"
	const amount = "insert into customer_events (customer_id, type, amount_try, occurred_at) values (1, 'purchase', $1, now())"
	const campaign = "insert into campaigns (brief, status) values ('brief', $1)"
	const segment = `insert into segment_versions (campaign_id, brief_hash, channels, criteria, offer, origin, model, effort, prompt_version, schema_version, catalog_version)
		values (1, 'hash', $1, '[]', '{}', $2, $3, $4, $5, '1', '1')`
	const content = "insert into content_versions (campaign_id, segment_version_id, channel, status, subject, body, origin) values (1, 1, $1, $2, $3, $4, $5)"
	const call = "insert into llm_calls (step, model, prompt_version, attempt) values ('audience', 'claude', '1', $1)"

	exec(t, conn, customer, 1, "905321110001", "one@example.com")
	exec(t, conn, consent, "sms", "905321110001")
	exec(t, conn, consent, "email", "one@example.com")
	exec(t, conn, event, "purchase")
	exec(t, conn, campaign, "draft")
	exec(t, conn, segment, []string{"sms", "email"}, "model", "claude", "high", "1")
	exec(t, conn, segment, []string{"sms"}, "human", nil, nil, nil)
	exec(t, conn, content, "email", "ready", "subject", "body", "model")
	exec(t, conn, content, "sms", "generating", nil, nil, "human")
	exec(t, conn, spend, 20, 0)
	exec(t, conn, amount, 0)
	exec(t, conn, call, 1)

	refused(t, conn, checkViolation, "a customer e-mail with a capital letter", customer, 2, nil, "Two@example.com")
	refused(t, conn, checkViolation, "a customer e-mail with a space in front", customer, 3, nil, " two@example.com")
	refused(t, conn, checkViolation, "an empty customer e-mail", customer, 4, nil, "")
	refused(t, conn, checkViolation, "a customer phone with a plus", customer, 5, "+905321110002", nil)
	refused(t, conn, checkViolation, "a customer phone with spaces", customer, 6, "0532 111 00 02", nil)
	refused(t, conn, checkViolation, "a customer phone without its country code", customer, 7, "05321110002", nil)
	refused(t, conn, checkViolation, "a customer phone that is too short", customer, 8, "9053211", nil)
	refused(t, conn, checkViolation, "a customer phone that is too long", customer, 11, "9053211100020000", nil)
	refused(t, conn, checkViolation, "a customer e-mail with a newline at the end", customer, 9, nil, "two@example.com\n")
	refused(t, conn, checkViolation, "a customer e-mail without an @", customer, 10, nil, "two")
	refused(t, conn, checkViolation, "consent for a phone that is not normalised", consent, "sms", "+905321110002")
	refused(t, conn, checkViolation, "consent for an e-mail that is not normalised", consent, "email", "Two@example.com")
	refused(t, conn, checkViolation, "consent for a phone without its country code", consent, "sms", "05321110002")
	refused(t, conn, checkViolation, "consent for an e-mail with a newline at the end", consent, "email", "two@example.com\n")
	refused(t, conn, checkViolation, "consent for a phone that is too short", consent, "sms", "9053211")
	refused(t, conn, checkViolation, "consent for a phone that is too long", consent, "sms", "9053211100020000")
	refused(t, conn, checkViolation, "consent for an e-mail without an @", consent, "email", "two")
	// One "@", with text on both sides: each part of that has a row, in both tables.
	refused(t, conn, checkViolation, "a customer e-mail with two @", customer, 12, nil, "two@@example.com")
	refused(t, conn, checkViolation, "a customer e-mail with nothing before the @", customer, 13, nil, "@example.com")
	refused(t, conn, checkViolation, "a customer e-mail with nothing after the @", customer, 14, nil, "two@")
	refused(t, conn, checkViolation, "consent for an e-mail with two @", consent, "email", "two@@example.com")
	refused(t, conn, checkViolation, "consent for an e-mail with nothing before the @", consent, "email", "@example.com")
	refused(t, conn, checkViolation, "consent for an e-mail with nothing after the @", consent, "email", "two@")
	// The address is one that the check on the address lets through for a
	// channel that is not SMS. So the refusal can only come from the check
	// on the channel: every check violation has the same code.
	refused(t, conn, checkViolation, "consent on a channel that does not exist", consent, "push", "two@example.com")
	refused(t, conn, checkViolation, "an event of a type that does not exist", event, "refund")
	refused(t, conn, checkViolation, "a campaign in a status that does not exist", campaign, "paused")
	refused(t, conn, checkViolation, "a segment version without a channel", segment, []string{}, "human", nil, nil, nil)
	refused(t, conn, checkViolation, "a segment version on a channel that does not exist", segment, []string{"push"}, "human", nil, nil, nil)
	refused(t, conn, checkViolation, "a segment version of an origin that does not exist", segment, []string{"sms"}, "robot", nil, nil, nil)
	refused(t, conn, checkViolation, "a segment version from a model without the model's name", segment, []string{"sms"}, "model", nil, "high", "1")
	refused(t, conn, checkViolation, "a segment version from a model without the effort", segment, []string{"sms"}, "model", "claude", nil, "1")
	refused(t, conn, checkViolation, "a segment version from a model without the prompt version", segment, []string{"sms"}, "model", "claude", "high", nil)
	refused(t, conn, checkViolation, "a ready text without a body", content, "sms", "ready", nil, nil, "model")
	refused(t, conn, checkViolation, "an SMS with a subject", content, "sms", "ready", "subject", "body", "model")
	refused(t, conn, checkViolation, "a text on a channel that does not exist", content, "push", "generating", nil, nil, "model")
	refused(t, conn, checkViolation, "a text in a status that does not exist", content, "sms", "sent", nil, "body", "model")
	refused(t, conn, checkViolation, "a text of an origin that does not exist", content, "sms", "generating", nil, nil, "robot")
	refused(t, conn, checkViolation, "a customer who has spent less than nothing", spend, 21, -1)
	refused(t, conn, checkViolation, "a purchase of less than nothing", amount, -1)
	refused(t, conn, checkViolation, "a model call with attempt 0", call, 0)
	refused(t, conn, uniqueViolation, "a second consent row for one phone", consent, "sms", "905321110001")
	refused(t, conn, uniqueViolation, "a second consent row for one e-mail address", consent, "email", "one@example.com")
}

// cancelOnOpen ends a context at the moment migrate starts to read the files:
// after it has taken the lock, and before it gives it back.
type cancelOnOpen struct {
	fs.FS
	cancel func()
}

func (f cancelOnOpen) Open(name string) (fs.File, error) {
	f.cancel()
	return f.FS.Open(name)
}

// A caller whose context ends in the middle must not leave with the lock:
// every other process would wait for it until that connection is closed.
func TestTheLockIsReleasedWhenTheContextEnds(t *testing.T) {
	// Two connections to one database: an advisory lock belongs to a database.
	url := testdb.New(t)
	other := testdb.Connect(t, url)
	conn := testdb.Connect(t, url)
	files := fstest.MapFS{"0001_a.sql": file("create table a (id int);")}
	if err := migrate(context.Background(), conn, files); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The outcome of this call does not matter here, only what it leaves.
	err := migrate(ctx, conn, cancelOnOpen{FS: files, cancel: cancel})
	t.Logf("migrate with a context that ends: %v", err)

	var free bool
	if err := other.QueryRow(context.Background(), "select pg_try_advisory_lock($1)", migrationLock).Scan(&free); err != nil {
		t.Fatal(err)
	}
	if !free && !conn.IsClosed() {
		t.Fatal("the connection is open and still holds the migration lock")
	}
}

// While one process migrates, another waits. Here a second connection holds
// the lock, as a migrating process would, and migrate must not get past it.
func TestMigrateWaitsForTheLock(t *testing.T) {
	url := testdb.New(t)
	holder := testdb.Connect(t, url)
	conn := testdb.Connect(t, url)
	exec(t, holder, "select pg_advisory_lock($1)", migrationLock)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	err := migrate(ctx, conn, fstest.MapFS{"0001_a.sql": file("create table a (id int);")})
	if err == nil {
		t.Fatal("migrate went on although another connection holds the migration lock")
	}
	if got := names(t, holder, "select table_name from information_schema.tables where table_schema = 'public'"); len(got) != 0 {
		t.Fatalf("migrate created %v without the lock", got)
	}
}

// Files that are new together are applied in the order of their names: each
// one builds on the ones before it.
func TestNewMigrationsAreAppliedInTheOrderOfTheirNames(t *testing.T) {
	conn := openEmpty(t)
	files := fstest.MapFS{
		"0001_a.sql": file("create table a (id int);"),
		"0002_b.sql": file("alter table a add column b int;"),
		"0003_c.sql": file("alter table a rename column b to c;"),
	}
	if err := migrate(context.Background(), conn, files); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// names returns them sorted.
	columns := names(t, conn, "select column_name from information_schema.columns where table_name = 'a'")
	if got := strings.Join(columns, ","); got != "c,id" {
		t.Fatalf("table a has the columns %s, want c and id", got)
	}
}

// What the lock is for: several processes start at the same moment on an
// empty database, and each calls Migrate. All of them have to succeed, and
// every file has to be applied once.
func TestSeveralProcessesCanMigrateAtTheSameMoment(t *testing.T) {
	// If one of them keeps the lock, the others wait for it. The limit ends
	// that wait with an error, so this test fails and does not hang.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	url := testdb.New(t)

	const processes = 6
	var conns []*pgx.Conn
	for len(conns) < processes {
		conns = append(conns, testdb.Connect(t, url))
	}
	first := conns[0]

	errs := make([]error, processes)
	var start, done sync.WaitGroup
	start.Add(1)
	for i, conn := range conns {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			errs[i] = Migrate(ctx, conn)
		}()
	}
	start.Done()
	done.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("process %d: %v", i, err)
		}
	}
	files, err := embedded.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(t, first, "select name from schema_migrations"); len(got) != len(files) {
		t.Fatalf("schema_migrations records %v, want one line for each of the %d files", got, len(files))
	}
}

// A process that serves asks whether the database has the schema of this
// build, and gets an answer that says what is off: nothing was applied, a
// migration is missing, one was applied with other content, or the database
// has one that this build does not know.
func TestWhetherTheDatabaseHasTheSchemaOfThisBuild(t *testing.T) {
	ctx := context.Background()
	conn := openEmpty(t)
	if err := Current(ctx, conn); err == nil {
		t.Error("an empty database counts as one with the schema of this build")
	}
	if err := Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if err := Current(ctx, conn); err != nil {
		t.Fatalf("a database that was just migrated: %v", err)
	}
	var last, checksum string
	if err := conn.QueryRow(ctx, "select name, checksum from schema_migrations order by name desc limit 1").Scan(&last, &checksum); err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]struct{ change, undo, says string }{
		"a migration that was not applied": {
			"delete from schema_migrations where name = $1 and $2 <> ''",
			"insert into schema_migrations (name, checksum) values ($1, $2)",
			last + " has not been applied",
		},
		"a migration with other content": {
			"update schema_migrations set checksum = 'x' || $2 where name = $1",
			"update schema_migrations set checksum = $2 where name = $1",
			last + " was applied to this database with other content",
		},
		"a migration this build does not have": {
			"insert into schema_migrations (name, checksum) values ('9999_later.sql', $2 || $1)",
			"delete from schema_migrations where name = '9999_later.sql' and $1 <> $2",
			"9999_later.sql was applied to this database but is not in this build",
		},
	} {
		if _, err := conn.Exec(ctx, c.change, last, checksum); err != nil {
			t.Fatal(err)
		}
		if err := Current(ctx, conn); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want an error that says %q", what, err, c.says)
		}
		if _, err := conn.Exec(ctx, c.undo, last, checksum); err != nil {
			t.Fatal(err)
		}
		if err := Current(ctx, conn); err != nil {
			t.Fatalf("%s, undone: %v", what, err)
		}
	}
}
