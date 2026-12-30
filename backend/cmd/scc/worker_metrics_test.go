package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/testbroker"
)

// A worker answers whether it is up, and tells the numbers that only it has:
// what the provider said to it and how deep the dead letter queues are. A
// queue that is gone takes its own number away and not the others, and does
// not disturb the sending.
func TestAWorkerTellsItsNumbers(t *testing.T) {
	ctx := context.Background()
	s := newStage(t)
	out, served, stop := s.work()
	at := s.address(out)
	settings := map[string]string{"WORKER_URL": at}
	if err := run(ctx, []string{"worker-health"}, env(settings), io.Discard); err != nil {
		t.Errorf("worker-health: %v", err)
	}
	campaign := s.approve()
	sent := func() (n int) {
		if err := s.conn.QueryRow(ctx, "select count(*) from deliveries where campaign_id = $1 and state = 'sent'", campaign).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for deadline := time.Now().Add(20 * time.Second); sent() != 2 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	conn := testbroker.Dial(t, s.vhost)
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.PublishWithContext(ctx, "notifications.dlx", "dlq.sms", true, false, amqp.Publishing{Body: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`scc_provider_answers_total{channel="sms",kind="accepted"} 1`, `scc_provider_answers_total{channel="email",kind="accepted"} 1`,
		"# TYPE scc_provider_answers_total counter", "scc_early_messages_total 0",
		`scc_dead_letter_queue_messages{channel="sms"} 1`, `scc_dead_letter_queue_messages{channel="email"} 0`,
	}
	var status int
	var body string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if status, body = fetch(t, at+"/metrics"); strings.Contains(body, want[4]) {
			break
		}
	}
	for _, line := range want {
		if status != http.StatusOK || !strings.Contains(body, line+"\n") {
			t.Errorf("status %d, and no line %q in:\n%s", status, line, body)
		}
	}

	if _, err := ch.QueueDelete("dlq.sms", false, false, false); err != nil {
		t.Fatal(err)
	}
	status, body = fetch(t, at+"/metrics")
	if status != http.StatusOK || strings.Contains(body, `scc_dead_letter_queue_messages{channel="sms"}`) || !strings.Contains(body, want[5]) || !strings.Contains(body, want[0]) || !strings.Contains(out.String(), "the depth of the dead letter queues is not known") {
		t.Errorf("with a queue that is gone: status %d\n%s", status, body)
	}
	if status, _ := fetch(t, at+"/healthz"); status != http.StatusOK {
		t.Errorf("healthz answers %d", status)
	}
	select {
	case err := <-served:
		t.Fatalf("the worker ended: %v", err)
	default:
	}
	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("the worker ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the worker did not stop")
	}
	if err := run(ctx, []string{"worker-health"}, env(settings), io.Discard); err == nil {
		t.Error("a worker that is gone is healthy")
	}
}

// A message that comes before its row is due is counted, and the count is told.
func TestAWorkerTellsHowOftenItWasEarly(t *testing.T) {
	s := newStage(t)
	campaign := s.approve()
	if _, err := s.conn.Exec(context.Background(), "update deliveries set next_attempt_at = now() + interval '4 seconds' where campaign_id = $1", campaign); err != nil {
		t.Fatal(err)
	}
	out, served, stop := s.work()
	defer stop()
	at := s.address(out)
	body := ""
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, body = fetch(t, at+"/metrics"); strings.Contains(body, "scc_early_messages_total 2\n") {
			break
		}
	}
	if !strings.Contains(body, "scc_early_messages_total 2\n") {
		t.Errorf("two messages were early, and the worker tells\n%s", body)
	}
	stop()
	if err := <-served; err != nil {
		t.Errorf("the worker ended with %v", err)
	}
}

// A broker that takes a connection and then says nothing costs the numbers of
// a worker one line, and not all of them.
func TestTheNumbersDoNotWaitForASilentBroker(t *testing.T) {
	s := newStage(t)
	address, deaf, hangUp := testbroker.Deaf(t, s.vhost)
	defer hangUp()
	s.env["AMQP_URL"] = address
	out, served, stop := s.work()
	defer stop()
	at := s.address(out)
	deaf.Store(true)
	time.Sleep(100 * time.Millisecond)
	began := time.Now()
	status, body := fetch(t, at+"/metrics")
	if took := time.Since(began); took > 6*time.Second || status != http.StatusOK ||
		!strings.Contains(body, "scc_early_messages_total 0\n") || strings.Contains(body, "scc_dead_letter_queue_messages{") {
		t.Errorf("after %v: status %d\n%s", took, status, body)
	}
	hangUp()
	stop()
	if err := <-served; err == nil {
		t.Log("the worker ended in order although its broker was gone")
	}
}

// A worker whose address is taken does not run without its health.
func TestAWorkerWithoutAnAddress(t *testing.T) {
	s := newStage(t)
	taken, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // closed below
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	s.env["WORKER_ADDR"] = taken.Addr().String()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := run(ctx, []string{"worker"}, env(s.env), io.Discard); err == nil || !strings.Contains(err.Error(), "listen on") {
		t.Errorf("the worker ended with %v", err)
	}
}
