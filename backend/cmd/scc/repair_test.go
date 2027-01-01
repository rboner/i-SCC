package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/testbroker"
)

// The commands for whoever runs the system, each from its arguments to what it
// changes: the dead rows of a campaign go out again while a worker runs, and
// the campaign is completed by that worker's sweeper. The messages the broker
// lost are asked for again, and a consent is taken back.
func TestTheCommandsThatRepair(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	campaign := s.approve()
	number := fmt.Sprint(campaign)
	do := func(args ...string) string {
		t.Helper()
		var out strings.Builder
		if err := run(ctx, args, env(s.env), &out); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out.String()
	}
	// The queues are there before the first command that clears one.
	_, _, stop := s.work()
	stop()

	// Both rows are dead, and their first messages were published long ago.
	for _, sql := range []string{
		"update outbox set published_at = now()",
		"update deliveries set state = 'dead', attempts = 6, attempt_no = 6, finished_at = now()",
		"update campaigns set status = 'completed'",
	} {
		if _, err := s.conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// The message of a dead row lies in its queue, and says nothing any more
	// once the row is back.
	ch, err := testbroker.Dial(t, s.vhost).Channel()
	if err != nil {
		t.Fatal(err)
	}
	var sms string
	if err := s.conn.QueryRow(ctx, "select id::text from deliveries where channel = 'sms'").Scan(&sms); err != nil {
		t.Fatal(err)
	}
	if err := ch.PublishWithContext(ctx, "notifications.dlx", "dlq.sms", true, false, amqp.Publishing{Body: []byte(`{"delivery_id": "` + sms + `", "attempt_no": 6}`)}); err != nil {
		t.Fatal(err)
	}
	depth := func() int {
		q, err := ch.QueueDeclarePassive("dlq.sms", true, false, false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		return q.Messages
	}
	for deadline := time.Now().Add(5 * time.Second); depth() != 1 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
	if said := do("dlq-redrive", number); !strings.Contains(said, "1 SMS and 1 e-mails back in the queue") || !strings.Contains(said, "dlq.sms dropped 1") || !strings.Contains(said, "dlq.email dropped 0") {
		t.Errorf("dlq-redrive said %q", said)
	}
	if n := depth(); n != 0 {
		t.Errorf("%d messages are left in the dead letter queue", n)
	}
	// The messages of the redrive are lost, and asked for again.
	if _, err := s.conn.Exec(ctx, "update outbox set published_at = now()"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.conn.Exec(ctx, "update deliveries set next_attempt_at = now() - interval '10 minutes'"); err != nil {
		t.Fatal(err)
	}
	if said := do("republish-overdue", number, "300"); !strings.Contains(said, "1 SMS and 1 e-mails, due for more than 300 seconds") {
		t.Errorf("republish-overdue said %q", said)
	}
	if said := do("withdraw-consent", " One@Example.com "); !strings.Contains(said, "no e-mail goes to that address any more; it belongs to 1 customers") || strings.Contains(strings.ToLower(said), "example") {
		t.Errorf("withdraw-consent said %q", said)
	}
	if said := do("withdraw-consent", "0532 111 99 99"); !strings.Contains(said, "no SMS goes to that address any more; it belongs to 0 customers") {
		t.Errorf("withdraw-consent for an address that nobody has said %q", said)
	}
	var allowed bool
	if err := s.conn.QueryRow(ctx, "select allowed from channel_consents where channel = 'sms' and address = '905321119999'").Scan(&allowed); err != nil || allowed {
		t.Errorf("the consent for that address is %v, %v; want it written down as taken back", allowed, err)
	}

	out, _, _ := s.work()
	var states, status string
	for deadline := time.Now().Add(20 * time.Second); status != "completed" && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if err := s.conn.QueryRow(ctx, "select (select string_agg(state, ' ' order by channel desc) from deliveries), status from campaigns where id = $1", campaign).Scan(&states, &status); err != nil {
			t.Fatal(err)
		}
	}
	if states != "sent skipped" || status != "completed" {
		t.Errorf("the SMS and the e-mail are %s, and the campaign is %s; the worker wrote: %s", states, status, out.String())
	}
}

// A broker takes the connection and then says nothing. The rows are back, and
// the command does not wait for it longer than for its own time.
func TestARedriveGivesUpOnASilentBroker(t *testing.T) {
	s := newStage(t)
	campaign := s.approve()
	address, deaf, hangUp := testbroker.Deaf(t, s.vhost)
	defer hangUp()
	deaf.Store(true)
	s.env["AMQP_URL"] = address
	defer func(before time.Duration) { clearWait = before }(clearWait)
	clearWait = 2 * time.Second
	// The caller sets no limit: the one of the command has to be enough. The
	// other limit is only for a command that has lost its own.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	began := time.Now()
	err := run(ctx, []string{"dlq-redrive", fmt.Sprint(campaign)}, env(s.env), io.Discard)
	if took := time.Since(began); err == nil || !strings.Contains(err.Error(), "the rows are back") || !strings.Contains(err.Error(), "the broker does not answer") || took > 10*time.Second {
		t.Errorf("%v after %v", err, took)
	}
}

// Somebody stops the command while it clears a long queue. It ends in order:
// the clearing is over before the connection it uses is closed, which the
// race detector watches, and the broker is not blamed. The test is the Go
// reviewer's.
func TestAStopWhileTheQueuesAreCleared(t *testing.T) {
	s := newStage(t)
	campaign := s.approve()
	_, served, stop := s.work() // declares the queues
	stop()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	ch, err := testbroker.Dial(t, s.vhost).Channel()
	if err != nil {
		t.Fatal(err)
	}
	const messages = 3000
	body := []byte(`{"delivery_id":"00000000-0000-4000-8000-000000000000","attempt_no":1}`)
	for range messages {
		if err := ch.PublishWithContext(context.Background(), "notifications.dlx", "dlq.sms", true, false, amqp.Publishing{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	left := func() int {
		q, err := ch.QueueDeclarePassive("dlq.sms", true, false, false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		return q.Messages
	}
	for deadline := time.Now().Add(20 * time.Second); left() != messages && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- run(ctx, []string{"dlq-redrive", fmt.Sprint(campaign)}, env(s.env), io.Discard) }()
	for deadline := time.Now().Add(20 * time.Second); left() == messages && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	cancel() // it is clearing now
	if err := <-ended; !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "the broker does not answer") {
		t.Errorf("a stop while the broker answers: %v", err)
	}
	if n := left(); n == 0 {
		t.Error("the queue was cleared to its end, so nothing was stopped")
	}
}

// What a command cannot do it says, and changes nothing.
func TestTheCommandsThatRepairRefuse(t *testing.T) {
	s := newStage(t)
	for what, c := range map[string]struct {
		args  []string
		usage bool
		says  string
	}{
		"no campaign":              {[]string{"dlq-redrive"}, true, ""},
		"one that is no number":    {[]string{"dlq-redrive", "x"}, true, "no number of a campaign"},
		"one below one":            {[]string{"republish-overdue", "0", "300"}, true, "no number of a campaign"},
		"no seconds":               {[]string{"republish-overdue", "1"}, true, ""},
		"seconds that are none":    {[]string{"republish-overdue", "1", "0"}, true, "no number of seconds"},
		"a campaign that is gone":  {[]string{"dlq-redrive", "999"}, false, "there is no such campaign"},
		"and to ask again for one": {[]string{"republish-overdue", "999", "300"}, false, "there is no such campaign"},
		"no address":               {[]string{"withdraw-consent"}, true, ""},
		"an empty one":             {[]string{"withdraw-consent", ""}, true, ""},
		"too many seconds":         {[]string{"republish-overdue", "1", "1000001"}, true, "from 1 to 1000000"},
		"an address that is none":  {[]string{"withdraw-consent", "12"}, false, "no e-mail address and no phone number"},
	} {
		err := run(context.Background(), c.args, env(s.env), io.Discard)
		if err == nil || errors.Is(err, errUsage) != c.usage || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Without a broker the rows are back, and the command says what is left to do.
	campaign := s.approve()
	if _, err := s.conn.Exec(context.Background(), "update deliveries set state = 'dead', attempts = 6, attempt_no = 6, finished_at = now()"); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{"DATABASE_URL": s.env["DATABASE_URL"], "AMQP_URL": "amqp://guest:guest@127.0.0.1:1/"}
	var out strings.Builder
	err := run(context.Background(), []string{"dlq-redrive", fmt.Sprint(campaign)}, env(settings), &out)
	if err == nil || !strings.Contains(err.Error(), "the rows are back") || !strings.Contains(out.String(), "1 SMS and 1 e-mails") {
		t.Errorf("%v, %q", err, out.String())
	}
	delete(settings, "AMQP_URL")
	if err := run(context.Background(), []string{"dlq-redrive", fmt.Sprint(campaign)}, env(settings), io.Discard); err == nil || !strings.Contains(err.Error(), "AMQP_URL is not set") {
		t.Errorf("without the address of a broker: %v", err)
	}
}
