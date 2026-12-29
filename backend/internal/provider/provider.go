// Package provider is the mock of the service that delivers an SMS or an
// e-mail. It stands in for a third party, so the sending code knows it only
// through docs/provider-contract.md, and it keeps a record of its own that
// the sending code can be checked against.
package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The channels.
const (
	SMS   = "sms"
	Email = "email"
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

// The ways to write Retry-After.
const (
	RetryAfterSeconds = "seconds"
	RetryAfterDate    = "date"
	RetryAfterMixed   = "mixed"
)

// MaxRetryAfter is the longest wait the provider asks for. The sender keeps
// its message unacknowledged while it waits, and the broker cancels a
// consumer that does so for half an hour.
const MaxRetryAfter = 60 * time.Second

// Config is what can be set on the mock.
type Config struct {
	// Limit is how many requests the provider accepts in any second, for
	// each channel.
	Limit int
	// Rates between 0 and 1 of requests that get an injected answer.
	RetryableRate float64 // a 500
	PermanentRate float64 // a 400
	ThrottleRate  float64 // a 429 with a Retry-After of one second
	LostRate      float64 // accepted, and the answer never arrives
	SlowRate      float64 // answered after SlowDelay
	// Every answer but that of an outage waits between DelayMin and DelayMax.
	DelayMin, DelayMax time.Duration
	SlowDelay          time.Duration
	// RetryAfter is seconds, date or mixed.
	RetryAfter string
}

// DefaultConfig is the provider of the brief: 100 a second, a few faults, and
// answers that take between 20 and 150 milliseconds.
func DefaultConfig() Config {
	return Config{
		Limit:         100,
		RetryableRate: 0.02,
		PermanentRate: 0.005,
		ThrottleRate:  0.001,
		LostRate:      0.002,
		SlowRate:      0.001,
		DelayMin:      20 * time.Millisecond,
		DelayMax:      150 * time.Millisecond,
		SlowDelay:     5500 * time.Millisecond,
		RetryAfter:    RetryAfterMixed,
	}
}

// Server answers the requests. Use New.
type Server struct {
	pool *pgxpool.Pool
	cfg  Config

	// What a test replaces: the clock, the waiting, and the dice.
	now   func() time.Time
	sleep func(time.Duration)

	// mu guards everything below, and cfg: a test changes the faults
	// while the server runs.
	mu       sync.Mutex
	random   *rand.Rand
	asDate   bool // the next mixed Retry-After is a date
	outage   map[string]time.Time
	throttle map[string]time.Time

	windows map[string]*window
}

// New returns a server on a database that has the provider's tables.
func New(pool *pgxpool.Pool, cfg Config) *Server {
	return &Server{
		pool:     pool,
		cfg:      cfg,
		now:      time.Now,
		sleep:    time.Sleep,
		random:   rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
		outage:   map[string]time.Time{},
		throttle: map[string]time.Time{},
		windows: map[string]*window{
			SMS:   {limit: cfg.Limit},
			Email: {limit: cfg.Limit},
		},
	}
}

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

// ServeHTTP is the whole provider: one path for messages, two for the
// commands, and one that says it is up.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/messages":
		s.message(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/control/outage":
		s.control(w, r, "outage_until", s.outage)
	case r.Method == http.MethodPost && r.URL.Path == "/control/throttle":
		s.control(w, r, "throttle_until", s.throttle)
	case r.Method == http.MethodGet && r.URL.Path == "/healthz":
		w.WriteHeader(http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}

// message is the body of a request to send one message.
type message struct {
	Channel string `json:"channel"`
	Address string `json:"address"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

// fingerprint is what "the same message" means for a key.
func (m message) fingerprint() string {
	var whole strings.Builder
	for _, part := range []string{m.Channel, m.Address, m.Subject, m.Text} {
		// The length in front keeps two parts from running into each other.
		whole.WriteString(strconv.Itoa(len(part)))
		whole.WriteByte(':')
		whole.WriteString(part)
	}
	sum := sha256.Sum256([]byte(whole.String()))
	return hex.EncodeToString(sum[:])
}

// message decides one request, in the order of the contract: an outage first,
// then a key that is known, then the limit, a throttle and the injected
// faults. The moment of arrival is taken before anything else, and the limit
// and the record use that moment, not the moment of the answer.
func (s *Server) message(w http.ResponseWriter, r *http.Request) {
	arrived := s.now()
	cfg := s.config()
	ctx := r.Context()
	key := r.Header.Get("Idempotency-Key")
	var m message
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&m); err != nil ||
		key == "" || (m.Channel != SMS && m.Channel != Email) || m.Address == "" || m.Text == "" {
		s.answer(ctx, w, arrived, m, key, PermanentError, http.StatusBadRequest, "")
		return
	}

	// 1. An outage. The provider is closed and does not even look at the key.
	if s.until(s.outage, m.Channel).After(arrived) {
		s.answer(ctx, w, arrived, m, key, Outage, http.StatusServiceUnavailable, "")
		return
	}

	// 2. A key that was accepted before gets its first answer again, whatever
	// the limit or the dice would say.
	var known string
	err := s.pool.QueryRow(ctx, "select fingerprint from accepted_keys where key = $1", key).Scan(&known)
	switch {
	case err == nil && known == m.fingerprint():
		s.pause()
		s.answer(ctx, w, arrived, m, key, Replayed, http.StatusOK, "")
		return
	case err == nil:
		s.pause()
		s.answer(ctx, w, arrived, m, key, Conflict, http.StatusUnprocessableEntity, "")
		return
	case !errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "the provider's database failed", http.StatusInternalServerError)
		return
	}

	// 3. A throttle, the injected faults and the limit. None of them leaves a
	// key behind.
	if until := s.until(s.throttle, m.Channel); until.After(arrived) {
		s.pause()
		s.answer(ctx, w, arrived, m, key, Throttled, http.StatusTooManyRequests, s.retryAfter(arrived, until.Sub(arrived)))
		return
	}
	dice := s.roll()
	switch {
	case dice < cfg.ThrottleRate:
		s.pause()
		s.answer(ctx, w, arrived, m, key, Throttled, http.StatusTooManyRequests, s.retryAfter(arrived, time.Second))
		return
	case dice < cfg.ThrottleRate+cfg.RetryableRate:
		s.pause()
		s.answer(ctx, w, arrived, m, key, RetryableError, http.StatusInternalServerError, "")
		return
	case dice < cfg.ThrottleRate+cfg.RetryableRate+cfg.PermanentRate:
		s.pause()
		s.answer(ctx, w, arrived, m, key, PermanentError, http.StatusBadRequest, "")
		return
	}
	if ok, wait := s.windows[m.Channel].take(arrived); !ok {
		s.pause()
		s.answer(ctx, w, arrived, m, key, RateLimited, http.StatusTooManyRequests, s.retryAfter(arrived, wait))
		return
	}

	// Accepting is inserting the key. Of two requests that come together with
	// one key, one inserts and the other finds the key taken.
	lost := s.roll() < cfg.LostRate
	result, status, err := s.accept(ctx, arrived, m, key, lost)
	if err != nil {
		http.Error(w, "the provider's database failed", http.StatusInternalServerError)
		return
	}
	s.pause()
	if lost && result == Accepted {
		// The provider has the message, and the sender never hears of it.
		if hijacker, ok := w.(http.Hijacker); ok {
			if conn, _, err := hijacker.Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
	}
	write(w, status, result)
}

// accept inserts the key and writes the record in one transaction, so that
// no key exists without its line in the record.
func (s *Server) accept(ctx context.Context, arrived time.Time, m message, key string, lost bool) (result string, status int, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	tag, err := tx.Exec(ctx,
		"insert into accepted_keys (key, channel, address, fingerprint, accepted_at) values ($1, $2, $3, $4, $5) on conflict (key) do nothing",
		key, m.Channel, m.Address, m.fingerprint(), arrived)
	if err != nil {
		return "", 0, err
	}
	result, status = Accepted, http.StatusOK
	if tag.RowsAffected() == 0 {
		// Another request with this key was accepted in the meantime.
		var known string
		if err := tx.QueryRow(ctx, "select fingerprint from accepted_keys where key = $1", key).Scan(&known); err != nil {
			return "", 0, err
		}
		result, lost = Replayed, false
		if known != m.fingerprint() {
			result, status = Conflict, http.StatusUnprocessableEntity
		}
	}
	if err := record(ctx, tx, arrived, m, key, result, status, lost); err != nil {
		return "", 0, err
	}
	return result, status, tx.Commit(ctx)
}

// answer writes the line of the record for a request that was not accepted
// now, and then the answer.
func (s *Server) answer(ctx context.Context, w http.ResponseWriter, arrived time.Time, m message, key, result string, status int, retryAfter string) {
	if _, err := s.pool.Exec(ctx,
		"insert into requests (arrived_at, channel, key, address, result, status) values ($1, $2, $3, $4, $5, $6)",
		arrived, m.Channel, key, m.Address, result, status); err != nil {
		http.Error(w, "the provider's database failed", http.StatusInternalServerError)
		return
	}
	if retryAfter != "" {
		w.Header().Set("Retry-After", retryAfter)
	}
	write(w, status, result)
}

func record(ctx context.Context, tx pgx.Tx, arrived time.Time, m message, key, result string, status int, lost bool) error {
	_, err := tx.Exec(ctx,
		"insert into requests (arrived_at, channel, key, address, result, status, lost_response) values ($1, $2, $3, $4, $5, $6, $7)",
		arrived, m.Channel, key, m.Address, result, status, lost)
	return err
}

// write sends the answer. A key that was accepted before gets the same body
// as the first time; that it was a repeat stands only in the record.
func write(w http.ResponseWriter, status int, result string) {
	body := map[string]string{"status": Accepted}
	if status != http.StatusOK {
		body = map[string]string{"error": result}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// config returns what is set on the mock at this moment.
func (s *Server) config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// until returns the moment up to which a control is on for a channel.
func (s *Server) until(controls map[string]time.Time, channel string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return controls[channel]
}

// roll returns a number from 0 up to 1.
func (s *Server) roll() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.random.Float64()
}

// pause is the time an answer takes: mostly a little, now and then longer
// than the sender is willing to wait.
func (s *Server) pause() {
	s.mu.Lock()
	delay := s.cfg.DelayMin
	if span := s.cfg.DelayMax - s.cfg.DelayMin; span > 0 {
		delay += time.Duration(s.random.Int64N(int64(span) + 1))
	}
	if s.cfg.SlowRate > 0 && s.random.Float64() < s.cfg.SlowRate {
		delay = s.cfg.SlowDelay
	}
	s.mu.Unlock()
	if delay > 0 {
		s.sleep(delay)
	}
}

// retryAfter writes how long to wait, as a number of seconds or as an HTTP
// date. Both are rounded up to a full second: a date that was rounded down
// would lie in the past when it arrives. The provider never asks for more
// than MaxRetryAfter.
func (s *Server) retryAfter(arrived time.Time, wait time.Duration) string {
	wait = min(max(wait, time.Second), MaxRetryAfter)
	s.mu.Lock()
	asDate := s.cfg.RetryAfter == RetryAfterDate
	if s.cfg.RetryAfter == RetryAfterMixed {
		asDate = s.asDate
		s.asDate = !s.asDate
	}
	s.mu.Unlock()
	if !asDate {
		return strconv.Itoa(int(math.Ceil(wait.Seconds())))
	}
	at := arrived.Add(wait)
	if rounded := at.Truncate(time.Second); !rounded.Equal(at) {
		at = rounded.Add(time.Second)
	}
	return at.UTC().Format(http.TimeFormat)
}

// control switches an outage or a throttle on for some seconds, for one
// channel or, without a channel, for both. Zero seconds switch it off.
func (s *Server) control(w http.ResponseWriter, r *http.Request, column string, controls map[string]time.Time) {
	var body struct {
		Channel string `json:"channel"`
		Seconds int    `json:"seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil ||
		body.Seconds < 0 || (body.Channel != "" && body.Channel != SMS && body.Channel != Email) {
		http.Error(w, `want {"channel": "sms" or "email" or "", "seconds": 0 or more}`, http.StatusBadRequest)
		return
	}
	channels := []string{body.Channel}
	if body.Channel == "" {
		channels = []string{SMS, Email}
	}
	until := s.now().Add(time.Duration(body.Seconds) * time.Second)
	for _, channel := range channels {
		// column is one of two constants of this file, never a value of the request.
		if _, err := s.pool.Exec(r.Context(),
			"insert into controls (channel, "+column+") values ($1, $2) on conflict (channel) do update set "+column+" = excluded."+column,
			channel, until); err != nil {
			http.Error(w, "the provider's database failed", http.StatusInternalServerError)
			return
		}
		s.mu.Lock()
		controls[channel] = until
		s.mu.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
}
