package worker

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/delivery"
)

// committing is a database in which the first commit of a transaction goes
// through and looks lost to a caller that has given up meanwhile: before it
// commits it runs a function, and afterwards it reports what the caller's
// context says. That is a claim whose answer the worker does not wait for.
type committing struct {
	DB
	once   atomic.Bool
	before func()
}

func (c *committing) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := c.DB.Begin(ctx)
	if err != nil || !c.once.CompareAndSwap(false, true) {
		return tx, err
	}
	return committingTx{tx, c.before}, nil
}

type committingTx struct {
	pgx.Tx
	before func()
}

func (c committingTx) Commit(ctx context.Context) error {
	c.before()
	if err := c.Tx.Commit(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	return ctx.Err()
}

// The stop comes while a claim is being committed. The claim is not given
// up: its row is claimed in PostgreSQL either way, and a worker that walked
// away would leave it claimed and never called, for the sweeper to count as
// a call that may have arrived. The call is made and its result written,
// like any call that is on its way at a stop.
func TestAStopDuringAClaimDoesNotLeaveTheRowBehind(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	b.exec("delete from outbox where routing_key = $1", broker.SendQueue(broker.Email))
	b.flush()
	db := &committing{DB: b.db}
	var w *running
	ready := make(chan struct{})
	db.before = func() {
		<-ready
		w.cancel()
	}
	w = b.run(quick(), db)
	close(ready)
	if err := w.ended(10 * time.Second); err != nil {
		t.Errorf("the worker ended with %v", err)
	}
	if r := b.row(sms); r.state != delivery.Sent || r.attempts != 1 {
		t.Errorf("the row whose claim was on its way at the stop is %+v, want sent", r)
	}
	if n := b.provider.count(); n != 1 {
		t.Errorf("the provider got %d calls, want 1", n)
	}
}

// A worker that is told to stop lets the call that is on its way end and
// writes its result, and puts back the message it had not claimed.
func TestAStopLetsACallFinishAndPutsTheRestBack(t *testing.T) {
	b := start(t)
	sms, email := b.approve()
	// The e-mail waits for its channel, unacknowledged; the SMS is called,
	// and the provider takes its time.
	if err := delivery.PauseChannel(context.Background(), b.db, broker.Email, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	b.provider.hold = release
	b.flush()
	w := b.run(quick(), nil)
	select {
	case <-b.provider.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the provider was not called")
	}
	eventually(t, 5*time.Second, "the e-mail is taken out of its queue", func() bool { return b.ready(broker.SendQueue(broker.Email)) == 0 })

	w.cancel()
	select {
	case err := <-w.done:
		t.Fatalf("the worker ended with %v while a call was on its way", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := w.ended(5 * time.Second); err != nil {
		t.Errorf("the worker ended with %v, want no error after a stop", err)
	}
	if r := b.row(sms); r.state != delivery.Sent {
		t.Errorf("the SMS whose call was on its way is %s, want sent", r.state)
	}
	if r := b.row(email); r.state != delivery.Queued {
		t.Errorf("the e-mail that was not claimed is %s, want queued", r.state)
	}
	eventually(t, 5*time.Second, "the e-mail is back in its queue", func() bool { return b.ready(broker.SendQueue(broker.Email)) == 1 })
	back, err := b.ch.Consume(broker.SendQueue(broker.Email), "", true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-back:
		// Put back, not lost with a channel that closed: the broker counts the
		// second as a failed delivery, and drops a message after twenty.
		if failed, counted := d.Headers["x-delivery-count"]; counted {
			t.Errorf("the message that was put back counts %v failed deliveries: %v", failed, d.Headers)
		}
		if !d.Redelivered {
			t.Error("the message in the queue is not the one that was put back")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the e-mail did not come back")
	}
	if !b.empty(broker.SendQueue(broker.SMS)) {
		t.Error("the message of the SMS, which was sent, is back in its queue")
	}
}

// A call that does not come back in the time it is given does not keep the
// worker from ending.
func TestAStopDoesNotWaitForEver(t *testing.T) {
	b := start(t)
	sms, _ := b.approve()
	release := make(chan struct{})
	defer close(release)
	b.provider.hold = release
	b.flush()
	cfg := quick()
	cfg.Grace = 300 * time.Millisecond
	w := b.run(cfg, nil)
	eventually(t, 5*time.Second, "both calls are on their way", func() bool { return b.provider.count() == 2 })
	stopped := time.Now()
	if err := w.stop(); err != nil {
		t.Errorf("the worker ended with %v", err)
	}
	if took := time.Since(stopped); took < 300*time.Millisecond || took > 3*time.Second {
		t.Errorf("the worker took %v to end, with 300 ms for the calls on their way", took)
	}
	if r := b.row(sms); r.state != delivery.Sending {
		t.Errorf("the row is %s, want still claimed: its call has not come back", r.state)
	}
	if said := b.log.String(); !strings.Contains(said, "calls are still on their way") {
		t.Errorf("the log: %q", said)
	}
}
