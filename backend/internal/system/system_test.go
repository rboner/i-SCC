// Package system tests the binary as it is deployed: every part in a process
// of its own, which can be killed. What one part does is tested where it is
// written; here is what only shows with several of them, and with time.
package system

import (
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/broker"
)

// Two workers and one campaign. One of them reads each queue, so that both
// together keep to the limit of the provider. The one that sends is killed
// in the middle, with calls on their way. The other takes over, and when the
// leases of the killed one are over it asks the provider again under the same
// keys: nobody is left out, and nobody gets two.
func TestTwoWorkersOneOfWhichIsKilled(t *testing.T) {
	t.Parallel()
	s := start(t, 750)
	workers := []*process{s.run("worker"), s.run("worker")}
	addresses := []string{workers[0].address(), workers[1].address()}
	s.approve()
	began := time.Now()
	s.until("a third is sent", 30*time.Second, func() bool { return s.count("select count(*) from deliveries where state = 'sent'") >= 500 })

	// The rate of the plan: more than 55 first calls a second, and with the
	// other worker standing by.
	for _, channel := range []string{broker.SMS, broker.Email} {
		if n := s.busiest(channel, "3 seconds"); n < 3*55 {
			t.Errorf("%d requests of %s in the best three seconds, want more than 55 a second", n, channel)
		}
	}
	active := 0
	if answers(t, addresses[1]) > answers(t, addresses[0]) {
		active = 1
	}
	workers[active].kill()
	killed := time.Now()
	// PostgreSQL ends what it had been sent before, and then the rows of the
	// killed worker are those that were claimed before that moment.
	time.Sleep(2 * time.Second)
	claimed := s.count("select count(*) from deliveries where state = 'sending' and last_attempt_at < $1", killed)
	s.until("the campaign is completed", 90*time.Second, s.completed)
	t.Logf("%d rows were claimed by the worker that was killed; the campaign took %v", claimed, time.Since(began).Round(time.Second))
	if claimed == 0 {
		t.Error("no call was on its way when the worker was killed, so this shows nothing")
	}
	if n := s.count("select count(*) from deliveries where maybe_delivered"); n < claimed {
		t.Errorf("%d rows are marked as maybe delivered, want at least the %d whose worker was killed", n, claimed)
	}
	if took := time.Since(began); took > 75*time.Second {
		t.Errorf("the campaign took %v", took)
	}
	s.right()
}

// The provider is closed for one channel, long enough for its retry queue to
// fill. The other channel goes on as if nothing had happened. Afterwards both
// queues of the first one are full, and together they keep to the limit.
func TestAnOutageOfOneChannel(t *testing.T) {
	t.Parallel()
	s := start(t, 500)
	if said, err := s.command("outage", "sms", "6"); err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	s.run("worker")
	s.run("worker")
	s.approve()
	s.until("every e-mail is sent", 30*time.Second, func() bool {
		return s.count("select count(*) from deliveries where channel = 'email' and state = 'sent'") == 500
	})
	if n := s.count("select count(*) from deliveries where channel = 'sms' and attempts > 0 and state <> 'sent'"); n == 0 {
		t.Error("no SMS waits for a repeat when the e-mails are done, so this shows nothing")
	}
	s.until("the campaign is completed", 90*time.Second, s.completed)
	if n := s.count("select count(*) from deliveries where channel = 'email' and attempts > 1"); n != 0 {
		t.Errorf("%d e-mails were tried again, and their channel was open", n)
	}
	// Both queues of the channel sent at the same time: more than one alone may.
	if n := s.busiest("sms", "3 seconds"); n <= 3*70 {
		t.Errorf("%d SMS in the best three seconds, so the two queues never sent together", n)
	}
	s.right()
}

// PostgreSQL is gone for a while in the middle of a campaign. The workers
// keep their messages, no message goes to a dead letter queue, and the
// campaign ends when the database is back.
func TestTheDatabaseIsGoneForAWhile(t *testing.T) {
	t.Parallel()
	s := start(t, 400)
	address, database := through(t, s.env["DATABASE_URL"])
	direct := s.env["DATABASE_URL"]
	s.env["DATABASE_URL"] = address
	s.run("worker").address()
	s.run("worker").address()
	s.approve()
	s.until("a quarter is sent", 30*time.Second, func() bool { return s.count("select count(*) from deliveries where state = 'sent'") >= 200 })
	database.set(true)
	time.Sleep(time.Second) // what was on its way has ended
	before := s.count("select count(*) from deliveries where state = 'sent'")
	time.Sleep(6 * time.Second)
	if n := s.count("select count(*) from deliveries where state = 'sent'"); n != before {
		t.Errorf("%d messages became sent without a database", n-before)
	}
	database.set(false)
	s.until("the campaign is completed", 90*time.Second, s.completed)
	s.env["DATABASE_URL"] = direct
	s.right()
}
