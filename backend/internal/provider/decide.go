package provider

import (
	"context"
	"net/http"
	"time"
)

// The words the provider writes into its record.
const (
	Accepted       = "accepted"        // 200: the provider took the message
	Replayed       = "replayed"        // 200: a key it had taken before
	Outage         = "outage"          // 503: the provider is closed
	RateLimited    = "rate_limited"    // 429: its own limit
	Throttled      = "throttled"       // 429: switched on by a command, or injected
	RetryableError = "retryable_error" // 500: injected
	PermanentError = "permanent_error" // 400: injected, or a request it cannot read
	Conflict       = "conflict"        // 422: a key it took before, with other content
)

// verdict is what the provider decides about a request.
type verdict struct {
	result string // the word for the record
	status int
	wait   time.Duration // for a 429: how long the sender is told to wait, from the arrival on
}

var (
	accepted       = verdict{result: Accepted, status: http.StatusOK}
	replayed       = verdict{result: Replayed, status: http.StatusOK}
	conflict       = verdict{result: Conflict, status: http.StatusUnprocessableEntity}
	outage         = verdict{result: Outage, status: http.StatusServiceUnavailable}
	permanentError = verdict{result: PermanentError, status: http.StatusBadRequest}
	retryableError = verdict{result: RetryableError, status: http.StatusInternalServerError}
)

func throttled(wait time.Duration) verdict {
	return verdict{result: Throttled, status: http.StatusTooManyRequests, wait: wait}
}

func rateLimited(wait time.Duration) verdict {
	return verdict{result: RateLimited, status: http.StatusTooManyRequests, wait: wait}
}

// handleMessage answers one request to send a message.
func (s *Server) handleMessage(w http.ResponseWriter, r *http.Request) {
	req := s.read(w, r)
	// The record does not depend on the sender staying: a sender that gives
	// up while the provider is still busy is in the record all the same.
	ctx := context.WithoutCancel(r.Context())
	v, settled, err := s.settle(ctx, req)
	switch {
	case err != nil:
		databaseFailed(w)
	case settled:
		s.answer(ctx, w, req, v)
	default:
		s.accept(ctx, w, req)
	}
}

// settle goes through the steps of the contract, in its order, and says
// whether one of them settles the request before it is accepted. A request
// that nothing settles has taken its place in the limit.
func (s *Server) settle(ctx context.Context, req request) (v verdict, settled bool, err error) {
	// 1. In an outage the provider looks at nothing but the channel, not at
	// the key and not at whether the rest can be read.
	if req.hasChannel() && s.isOn(s.outage, req) {
		return outage, true, nil
	}
	if !req.isComplete() {
		return permanentError, true, nil
	}
	// 2. A key that was accepted before gets its first answer again, whatever
	// the limit or the dice would say.
	if v, found, err := s.known(ctx, req); found || err != nil {
		return v, found, err
	}
	// 3. A throttle, the injected faults and the limit. None of them leaves a
	// key behind.
	if s.isOn(s.throttle, req) {
		return throttled(s.until(s.throttle, req).Sub(req.arrived)), true, nil
	}
	if v, injected := s.injectFault(); injected {
		return v, true, nil
	}
	return s.checkLimit(ctx, req)
}

// injectFault rolls the dice once for the faults that have a status.
func (s *Server) injectFault() (v verdict, injected bool) {
	cfg, dice := s.config(), s.roll()
	switch {
	case dice < cfg.ThrottleRate:
		return throttled(time.Second), true
	case dice < cfg.ThrottleRate+cfg.RetryableRate:
		return retryableError, true
	case dice < cfg.ThrottleRate+cfg.RetryableRate+cfg.PermanentRate:
		return permanentError, true
	}
	return verdict{}, false
}

// checkLimit takes a place in the limit of the channel, or refuses.
func (s *Server) checkLimit(ctx context.Context, req request) (v verdict, settled bool, err error) {
	ok, wait := s.windows[req.message.Channel].take(req.arrived)
	if ok {
		return verdict{}, false, nil
	}
	// A request with this key may have been accepted while this one was on
	// its way here. Then it is a repeat, and a repeat is never refused.
	if v, found, err := s.known(ctx, req); found || err != nil {
		return v, found, err
	}
	return rateLimited(wait), true, nil
}

// accept takes the message, unless another request with its key was faster.
func (s *Server) accept(ctx context.Context, w http.ResponseWriter, req request) {
	lost := s.roll() < s.config().LostRate
	v, err := s.insertKey(ctx, req, lost)
	if err != nil || v != accepted {
		// The limit counts acceptances, and this was none.
		s.windows[req.message.Channel].giveBack(req.arrived)
	}
	if err != nil {
		databaseFailed(w)
		return
	}
	s.pause()
	if lost && v == accepted && cutOff(w) {
		return
	}
	write(w, v)
}
