package provider

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"
)

// MaxRetryAfter is the longest wait the provider asks for. The sender keeps
// its message unacknowledged while it waits, and the broker cancels a
// consumer that does so for half an hour.
const MaxRetryAfter = 60 * time.Second

// answer is for a request that is not accepted now. It writes the line of the
// record first, so that the line is there whatever happens to the answer,
// then takes the time an answer takes, and then answers.
func (s *Server) answer(ctx context.Context, w http.ResponseWriter, req request, v verdict) {
	if err := writeDown(ctx, s.pool, req, v, false); err != nil {
		s.databaseFailed(w, err)
		return
	}
	// A provider that is closed says so at once.
	if v != outage {
		s.pause()
	}
	if v.status == http.StatusTooManyRequests {
		// The time the answer took is over already. What is left is counted
		// from now, so that a date in the header has not passed on arrival.
		answered := s.now()
		w.Header().Set("Retry-After", s.retryAfter(answered, v.wait-answered.Sub(req.arrived)))
	}
	write(w, v)
}

// write sends the answer. A key that was accepted before gets the same body
// as the first time; that it was a repeat stands only in the record.
func write(w http.ResponseWriter, v verdict) {
	body := map[string]string{"status": Accepted}
	if v.status != http.StatusOK {
		body = map[string]string{"error": v.result}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(v.status)
	_ = json.NewEncoder(w).Encode(body)
}

// cutOff loses an answer: the provider has the message, and the sender never
// hears of it. The answer ends after its first bytes. A connection that is
// closed before any byte makes Go's own client send the request again by
// itself, and the sender would not notice the loss.
func cutOff(w http.ResponseWriter) bool {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		return false
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		return false
	}
	_, _ = conn.Write([]byte("HTTP/1.1 "))
	_ = conn.Close()
	return true
}

// pause is the time an answer takes: mostly a little, now and then longer
// than the sender is willing to wait.
func (s *Server) pause() {
	if delay := s.delay(); delay > 0 {
		s.sleep(delay)
	}
}

func (s *Server) delay() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	delay := s.cfg.DelayMin
	if span := s.cfg.DelayMax - s.cfg.DelayMin; span > 0 {
		delay += time.Duration(s.random.Int64N(int64(span) + 1))
	}
	if s.cfg.SlowRate > 0 && s.random.Float64() < s.cfg.SlowRate {
		delay = s.cfg.SlowDelay
	}
	return delay
}

// retryAfter writes how long to wait from the moment of the answer, as a
// number of seconds or as an HTTP date. Both are whole seconds and at least
// one.
func (s *Server) retryAfter(answered time.Time, wait time.Duration) string {
	wait = min(max(wait, time.Second), MaxRetryAfter)
	if s.nextIsDate() {
		return dateAfter(answered, wait)
	}
	return strconv.Itoa(int(math.Ceil(wait.Seconds())))
}

// nextIsDate says which form comes next: with "mixed" they take turns.
func (s *Server) nextIsDate() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.RetryAfter != RetryAfterMixed {
		return s.cfg.RetryAfter == RetryAfterDate
	}
	date := s.asDate
	s.asDate = !s.asDate
	return date
}

// dateAfter is the end of a wait as an HTTP date. It is rounded up, because
// one that was rounded down could lie in the past when it arrives; and it is
// taken a second back when the rounding would carry it past MaxRetryAfter,
// which the provider never exceeds.
func dateAfter(answered time.Time, wait time.Duration) string {
	at := answered.Add(wait)
	if rounded := at.Truncate(time.Second); !rounded.Equal(at) {
		at = rounded.Add(time.Second)
	}
	if at.Sub(answered) > MaxRetryAfter {
		at = at.Add(-time.Second)
	}
	return at.UTC().Format(http.TimeFormat)
}
