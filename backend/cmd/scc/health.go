package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/metrics"
	"github.com/rboner/i-SCC/backend/internal/worker"
)

// workerServer answers what is asked of a worker: whether its process is up,
// and the numbers that only it has.
func workerServer(w *worker.Worker, depths func(context.Context) (map[string]int, error), log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(out http.ResponseWriter, _ *http.Request) {
		out.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(out).Encode(map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /metrics", func(out http.ResponseWriter, r *http.Request) {
		answers := metrics.Metric{Name: "scc_provider_answers_total", Type: metrics.Counter, Help: "Answers of the provider to this worker, by channel and kind."}
		for a, n := range w.Answers() {
			answers.Samples = append(answers.Samples, metrics.Sample{Labels: []string{"channel", a.Channel, "kind", a.Kind}, Value: float64(n)})
		}
		numbers := []metrics.Metric{answers,
			{Name: "scc_early_messages_total", Type: metrics.Counter, Help: "Messages that came to this worker before their row was due. A few are the difference of two clocks; many mean that the broker holds nothing back.", Samples: []metrics.Sample{{Value: float64(w.Early())}}}}
		// A broker that does not answer takes away its own number and not
		// the others. The line is then missing, which an alert can see.
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		found, err := depths(ctx)
		if err != nil {
			log.Warn("the depth of the dead letter queues is not known", "error", err)
		}
		depth := metrics.Metric{Name: "scc_dead_letter_queue_messages", Type: metrics.Gauge, Help: "Messages in the dead letter queue of a channel."}
		for channel, n := range found {
			depth.Samples = append(depth.Samples, metrics.Sample{Labels: []string{"channel", channel}, Value: float64(n)})
		}
		out.Header().Set("Content-Type", metrics.ContentType)
		if err := metrics.Write(out, append(numbers, depth)); err != nil {
			log.Warn("the metrics were not sent", "error", err)
		}
	})
	return mux
}

// deadLetters asks the broker how many messages each dead letter queue has,
// and returns those it knows together with what went wrong.
// It opens a connection for the question and closes it: a passive
// declaration of a queue that is missing closes its AMQP channel, and must
// not close one that sends messages.
func deadLetters(ctx context.Context, amqpURL string) (map[string]int, error) {
	type found struct {
		depths map[string]int
		err    error
	}
	done := make(chan found, 1)
	go func() {
		depths := map[string]int{}
		err := func() error {
			conn, err := broker.Dial(amqpURL)
			if err != nil {
				return fmt.Errorf("connect to the broker: %w", err)
			}
			defer within(closeWait, func() { _ = conn.Close() })
			var missing error
			for _, channel := range []string{broker.SMS, broker.Email} {
				n, err := depth(conn, broker.DeadLetterQueue(channel))
				if err != nil {
					missing = errors.Join(missing, err)
					continue
				}
				depths[channel] = n
			}
			return missing
		}()
		done <- found{depths, err}
	}()
	select {
	case f := <-done:
		return f.depths, f.err
	case <-ctx.Done():
		return nil, fmt.Errorf("the broker does not answer: %w", ctx.Err())
	}
}

func depth(conn *amqp.Connection, queue string) (int, error) {
	ch, err := conn.Channel()
	if err != nil {
		return 0, fmt.Errorf("open an AMQP channel: %w", err)
	}
	defer func() { _ = ch.Close() }()
	q, err := ch.QueueDeclarePassive(queue, true, false, false, false, nil)
	if err != nil {
		return 0, fmt.Errorf("look at %s: %w", queue, err)
	}
	return q.Messages, nil
}

// askHealth fails unless a process answers a path with 200. The image has no
// shell, so the healthcheck of a container is the binary itself.
func askHealth(ctx context.Context, what, at, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(at, "/")+path, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("the %s does not answer: %w", what, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		said, _ := io.ReadAll(io.LimitReader(response.Body, 500))
		return fmt.Errorf("the %s is not ready: status %d: %s", what, response.StatusCode, strings.TrimSpace(string(said)))
	}
	return nil
}
