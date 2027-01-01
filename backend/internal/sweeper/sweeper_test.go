package sweeper

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/delivery"
	"github.com/rboner/i-SCC/backend/internal/store"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// lines is a log that a test reads while it is written.
type lines struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// shaky is a database whose first transactions fail.
type shaky struct {
	delivery.DB
	left atomic.Int32
}

func (s *shaky) Begin(ctx context.Context) (pgx.Tx, error) {
	if s.left.Add(-1) >= 0 {
		return nil, errors.New("the database does not answer")
	}
	return s.DB.Begin(ctx)
}

// Attempts whose worker is gone are ended, all of them and not only the first
// hundred, and a campaign that has no open row left is completed. A database
// that fails at first is asked again, and a stop ends the sweeper.
func TestASweeper(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	address := testdb.New(t)
	if err := store.Migrate(ctx, testdb.Connect(t, address)); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	const rows = 230
	// Campaign 1 has rows in sending whose lease is over, and one whose
	// lease is not. Campaign 2 has everything behind it.
	for _, sql := range []string{
		"insert into campaigns (brief, status) values ('one', 'sending'), ('two', 'sending')",
		`insert into customers (id, last_name, birth_date, language, loyalty_tier, phone)
		 select g, 'Test', '1990-01-01', 'tr', 'standard', (905320000000 + g)::text from generate_series(1, 232) g`,
		`insert into deliveries (campaign_id, customer_id, channel, address, body, state, attempts, next_attempt_at, lease_token, lease_until)
		 select 1, id, 'sms', phone, 'hello', 'sending', 0, now(), gen_random_uuid(), now() + case when id <= 230 then interval '-1 second' else interval '1 hour' end from customers where id <= 231`,
		`insert into deliveries (campaign_id, customer_id, channel, address, body, state, attempts, next_attempt_at, finished_at)
		 select 2, id, 'sms', phone, 'hello', 'sent', 1, now(), now() from customers where id = 232`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	log, db := &lines{}, &shaky{DB: pool}
	db.left.Store(2)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		Sweeper{DB: db, Backoff: delivery.Backoff{Unit: time.Second, Random: func() float64 { return 0 }}, Log: slog.New(slog.NewTextHandler(log, nil)), Every: 50 * time.Millisecond}.Run(ctx)
	}()

	var waiting, sending int
	var states string
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if err := pool.QueryRow(ctx, "select count(*) filter (where state = 'retry_wait' and maybe_delivered and attempts = 1), count(*) filter (where state = 'sending'), (select string_agg(status, ' ' order by id) from campaigns) from deliveries").Scan(&waiting, &sending, &states); err != nil {
			t.Fatal(err)
		}
		if waiting == rows && states == "sending completed" {
			break
		}
	}
	if waiting != rows || sending != 1 || states != "sending completed" {
		t.Errorf("%d rows wait for a repeat, %d are still in sending, and the campaigns are %q", waiting, sending, states)
	}
	stop()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the sweeper did not stop")
	}
	said := log.String()
	if n := strings.Count(said, "will try again"); n != 2 {
		t.Errorf("%d errors were logged, want the two there were: %s", n, said)
	}
	if !strings.Contains(said, "their lease ran out") || !strings.Contains(said, "completed") {
		t.Errorf("the log: %s", said)
	}
}

// A step that gets no answer is given up, and does not keep the sweeper.
func TestAStopDuringAStep(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	log := &lines{}
	ended := make(chan struct{})
	entered := make(chan struct{}, 10)
	go func() {
		defer close(ended)
		Sweeper{DB: hanging{entered}, Log: slog.New(slog.NewTextHandler(log, nil))}.Run(ctx)
	}()
	<-entered
	stop()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the sweeper did not stop")
	}
	if said := log.String(); said != "" {
		t.Errorf("a stop is logged as an error: %s", said)
	}
}

// hanging is a database that never answers. It checks that it is not waited
// for without a limit.
type hanging struct{ entered chan struct{} }

func (h hanging) Begin(ctx context.Context) (pgx.Tx, error) {
	if left, limited := ctx.Deadline(); !limited || time.Until(left) > Limit {
		panic("a step without a limit")
	}
	h.entered <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}
