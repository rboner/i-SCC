package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// MaxControlSeconds is the longest outage or throttle a command can ask for:
// a day.
const MaxControlSeconds = 24 * 60 * 60

// Load reads an outage or a throttle that was switched on before a restart.
func (s *Server) Load(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, "select channel, outage_until, throttle_until from controls")
	if err != nil {
		return fmt.Errorf("read the controls: %w", err)
	}
	defer rows.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	for rows.Next() {
		var channel string
		var outage, throttle *time.Time
		if err := rows.Scan(&channel, &outage, &throttle); err != nil {
			return fmt.Errorf("read the controls: %w", err)
		}
		if outage != nil {
			s.outage[channel] = *outage
		}
		if throttle != nil {
			s.throttle[channel] = *throttle
		}
	}
	return rows.Err()
}

// until returns the moment up to which a control is on for the channel of a
// request.
func (s *Server) until(controls map[string]time.Time, req request) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return controls[req.message.Channel]
}

// isOn says whether a control was on when a request arrived.
func (s *Server) isOn(controls map[string]time.Time, req request) bool {
	return s.until(controls, req).After(req.arrived)
}

// controlRequest is the body of a command: an outage or a throttle for some
// seconds, for one channel or, without a channel, for both.
type controlRequest struct {
	Channel string `json:"channel"`
	Seconds int    `json:"seconds"`
}

func (c controlRequest) isValid() bool {
	return c.Seconds >= 0 && c.Seconds <= MaxControlSeconds && (c.Channel == "" || c.Channel == SMS || c.Channel == Email)
}

func (c controlRequest) channels() []string {
	if c.Channel == "" {
		return []string{SMS, Email}
	}
	return []string{c.Channel}
}

// handleControl switches a control on, or off with zero seconds. column is
// where the database keeps it, and controls where the server does.
func (s *Server) handleControl(w http.ResponseWriter, r *http.Request, column string, controls map[string]time.Time) {
	var c controlRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&c); err != nil || !c.isValid() {
		http.Error(w, `want {"channel": "sms" or "email" or "", "seconds": 0 to 86400}`, http.StatusBadRequest)
		return
	}
	// Zero seconds end it, and the end is then no moment at all. Were it this
	// moment, a request that arrived a little earlier and is still being read
	// would find an end after its arrival, and be answered as in an outage
	// that nobody switched on.
	var until time.Time
	if c.Seconds > 0 {
		until = s.now().Add(time.Duration(c.Seconds) * time.Second)
	}
	for _, channel := range c.channels() {
		if err := s.storeControl(r.Context(), column, channel, until); err != nil {
			databaseFailed(w)
			return
		}
		s.mu.Lock()
		controls[channel] = until
		s.mu.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
}

// storeControl keeps a control for a provider that is started again. No moment
// at all is null.
func (s *Server) storeControl(ctx context.Context, column, channel string, until time.Time) error {
	var stored *time.Time
	if !until.IsZero() {
		stored = &until
	}
	// column is one of two constants of this package, never a value of a request.
	_, err := s.pool.Exec(ctx,
		"insert into controls (channel, "+column+") values ($1, $2) on conflict (channel) do update set "+column+" = excluded."+column,
		channel, stored)
	return err
}
