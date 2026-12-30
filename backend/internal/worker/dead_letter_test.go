package worker

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/deadletter"
	"github.com/rboner/i-SCC/backend/internal/delivery"
	mock "github.com/rboner/i-SCC/backend/internal/provider"
	"github.com/rboner/i-SCC/backend/internal/sender"
	"github.com/rboner/i-SCC/backend/internal/testbroker"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// The whole way through the dead letter queue. The provider fails for six
// calls: the row is dead, its campaign can be completed, and one message
// lies in the dead letter queue. The redrive puts the row back and clears
// the queue, and the next call goes through, after one more failure, under
// the same key. The e-mail has lost its consent meanwhile and gets no call.
func TestTheWayThroughTheDeadLetterQueue(t *testing.T) {
	b := start(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	sms, email := b.approve()
	outage := slices.Repeat([]delivery.Result{{Kind: delivery.Retryable, Error: "503 outage"}}, delivery.MaxCalls)
	b.provider.answer(sms, append(outage, delivery.Result{Kind: delivery.Retryable, Error: "503 once more"})...)
	b.provider.answer(email, outage...)
	relayed := make(chan error, 1)
	go func() { relayed <- b.relay.Run(ctx, b.db, 10*time.Millisecond, slog.New(slog.DiscardHandler)) }()
	cfg := quick()
	cfg.Backoff.Unit = 10 * time.Millisecond
	b.run(cfg, nil)
	for _, id := range []string{sms, email} {
		if r := b.until(id, delivery.Dead); r.attempts != 6 || r.attemptNo != 6 || len(b.provider.got(id)) != 6 {
			t.Errorf("the row is %+v after %d calls, want dead after six", r, len(b.provider.got(id)))
		}
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		eventually(t, 5*time.Second, "one message is in "+broker.DeadLetterQueue(channel), func() bool { return b.ready(broker.DeadLetterQueue(channel)) == 1 })
	}
	if n, err := delivery.CompleteCampaigns(ctx, b.db); err != nil || n != 1 {
		t.Errorf("%d campaigns were completed, %v; want the one whose rows are dead", n, err)
	}
	b.exec("update channel_consents set allowed = false where channel = 'email'")

	var campaign int64
	if err := b.db.QueryRow(ctx, "select campaign_id from deliveries where id = $1", sms).Scan(&campaign); err != nil {
		t.Fatal(err)
	}
	if back, err := delivery.Redrive(ctx, b.db, campaign, time.Now()); err != nil || len(back) != 2 {
		t.Fatalf("%v, %v", back, err)
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		if done, err := deadletter.Clear(ctx, b.conn, b.db, channel, slog.New(slog.DiscardHandler)); err != nil || done != (deadletter.Cleared{Dropped: 1}) {
			t.Errorf("%s: %+v, %v; want its one message dropped", channel, done, err)
		}
	}
	if r := b.until(sms, delivery.Sent); r.attempts != 2 || r.attemptNo != 8 || len(b.provider.got(sms)) != 8 {
		t.Errorf("the SMS is %+v after %d calls, want sent at the second call after the redrive", r, len(b.provider.got(sms)))
	}
	if r := b.until(email, delivery.Skipped); len(b.provider.got(email)) != 6 {
		t.Errorf("the e-mail is %+v after %d calls, want no call without consent", r, len(b.provider.got(email)))
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		if n := b.ready(broker.DeadLetterQueue(channel)); n != 0 {
			t.Errorf("%d messages are left in %s", n, broker.DeadLetterQueue(channel))
		}
	}
	stop()
	if err := <-relayed; err != nil {
		t.Errorf("the relay ended with %v", err)
	}
}

// A queue loses its messages. The rows stay open, and nothing repairs them
// by itself. Asked for again, they go out, each with one call, also when a
// message was not lost after all and comes twice.
func TestLostMessagesAreAskedForAgain(t *testing.T) {
	ctx := context.Background()
	b := start(t)
	sms, email := b.approve()
	b.flush()
	eventually(t, 5*time.Second, "both messages are in their queues", func() bool {
		return b.ready(broker.SendQueue(broker.SMS)) == 1 && b.ready(broker.SendQueue(broker.Email)) == 1
	})
	if n, err := b.ch.QueuePurge(broker.SendQueue(broker.SMS), false); err != nil || n != 1 {
		t.Fatalf("%d messages were lost, %v", n, err)
	}
	var campaign int64
	if err := b.db.QueryRow(ctx, "select campaign_id from deliveries where id = $1", sms).Scan(&campaign); err != nil {
		t.Fatal(err)
	}
	if asked, err := delivery.Republish(ctx, b.db, campaign, time.Second, time.Now().Add(time.Minute)); err != nil || len(asked) != 2 {
		t.Fatalf("%v, %v", asked, err)
	}
	b.flush()
	b.run(quick(), nil)
	for _, id := range []string{sms, email} {
		b.until(id, delivery.Sent)
	}
	for _, channel := range []string{broker.SMS, broker.Email} {
		eventually(t, 5*time.Second, "no message is left", func() bool { return b.ready(broker.SendQueue(channel)) == 0 })
	}
	if a, e := len(b.provider.got(sms)), len(b.provider.got(email)); a != 1 || e != 1 {
		t.Errorf("%d and %d calls, want one for each row", a, e)
	}
}

// The answer to the first call is lost: the provider has the message, and
// nobody here knows. Then the provider is closed until the row is dead. After
// the redrive the key says that the message was accepted long ago: the row is
// sent, and the customer has one message. This one runs against the mock
// provider itself.
func TestALostAnswerOutlivesTheDeadLetterQueue(t *testing.T) {
	b := start(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	record, err := pgxpool.New(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer record.Close()
	if err := mock.CreateSchema(ctx, record); err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(mock.New(record, mock.Config{Limit: 100, RetryAfter: mock.RetryAfterSeconds, LostRate: 1}))
	defer web.Close()
	client, err := sender.New(web.URL, time.Second, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	control := func(seconds int) {
		t.Helper()
		response, err := http.Post(web.URL+"/control/outage", "application/json", strings.NewReader(fmt.Sprintf(`{"seconds": %d}`, seconds)))
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
	}
	// The outage begins with the first acceptance, so that no repeat gets through.
	sms, email := b.approve()
	b.exec("update outbox set published_at = now() where delivery_id = $1", email)
	closing := senderFunc(func(ctx context.Context, id string, m sender.Message) delivery.Result {
		result := client.Send(ctx, id, m)
		if len(b.provider.got(id)) == 0 {
			control(3600)
		}
		_ = b.provider.Send(ctx, id, m) // counts the call
		return result
	})
	relayed := make(chan error, 1)
	go func() { relayed <- b.relay.Run(ctx, b.db, 10*time.Millisecond, slog.New(slog.DiscardHandler)) }()
	cfg := quick()
	cfg.Backoff.Unit = 10 * time.Millisecond
	conn := testbroker.Dial(t, b.vhost)
	w, err := New(conn, b.db, closing, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- w.Run(ctx) }()

	if r := b.until(sms, delivery.Dead); !r.maybe || r.attempts != 6 {
		t.Errorf("the row is %+v, want dead with the mark of the lost answer", r)
	}
	control(0)
	var campaign int64
	if err := b.db.QueryRow(ctx, "select campaign_id from deliveries where id = $1", sms).Scan(&campaign); err != nil {
		t.Fatal(err)
	}
	if back, err := delivery.Redrive(ctx, b.db, campaign, time.Now()); err != nil || back[broker.SMS] != 1 {
		t.Fatal(back, err)
	}
	if r := b.until(sms, delivery.Sent); r.attempts != 1 || !r.maybe {
		t.Errorf("the row is %+v, want sent at the first call after the redrive", r)
	}
	var results string
	if err := record.QueryRow(ctx, "select string_agg(result, ' ' order by id) from requests").Scan(&results); err != nil {
		t.Fatal(err)
	}
	if results != "accepted outage outage outage outage outage replayed" {
		t.Errorf("the provider wrote down %q", results)
	}
	stop()
	for what, end := range map[string]chan error{"relay": relayed, "worker": ended} {
		if err := <-end; err != nil {
			t.Errorf("the %s ended with %v", what, err)
		}
	}
}

type senderFunc func(ctx context.Context, id string, m sender.Message) delivery.Result

func (f senderFunc) Send(ctx context.Context, id string, m sender.Message) delivery.Result {
	return f(ctx, id, m)
}
