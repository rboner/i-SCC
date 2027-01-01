package worker

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/deadletter"
	"github.com/rboner/i-SCC/backend/internal/delivery"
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
