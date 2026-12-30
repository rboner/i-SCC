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
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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

func (m message) fingerprint() string { return Fingerprint(m.Channel, m.Address, m.Subject, m.Text) }

// Fingerprint is what "the same message" means for a key. The record has it
// in the place of the text.
func Fingerprint(channel, address, subject, text string) string {
	var whole strings.Builder
	for _, part := range []string{channel, address, subject, text} {
		// The length in front keeps two parts from running into each other.
		whole.WriteString(strconv.Itoa(len(part)))
		whole.WriteByte(':')
		whole.WriteString(part)
	}
	sum := sha256.Sum256([]byte(whole.String()))
	return hex.EncodeToString(sum[:])
}

// message decides one request, in the order of the contract: an outage first,
// then a key that is known, then a throttle, the injected faults and the
// limit. The moment of arrival is taken before anything else, and the limit
// and the record use that moment, not the moment of the answer.
func (s *Server) message(w http.ResponseWriter, r *http.Request) {
	arrived := s.now()
	cfg := s.config()
	// The record does not depend on the sender staying: a sender that gives
	// up while the provider is still busy is in the record all the same.
	ctx := context.WithoutCancel(r.Context())
	key := r.Header.Get("Idempotency-Key")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	var m message
	// A body that is longer than the provider reads is not decoded at all:
	// its first part could look like a whole message. A body with one field
	// of the wrong kind still gives the other fields.
	readable := err == nil && json.Unmarshal(body, &m) == nil
	// What is not text the decoder replaces without a word, by the sign for
	// "here was something I could not read": a byte that is not UTF-8, and
	// half of a pair of escapes. Two different texts would become the same
	// one, and the request would look like one the provider can read. Nobody
	// sends that sign on purpose, so a value that holds it is not read.
	for _, value := range []string{m.Channel, m.Address, m.Subject, m.Text} {
		if strings.ContainsRune(value, utf8.RuneError) {
			readable = false
		}
	}
	channel := m.Channel == SMS || m.Channel == Email
	// A key that is too long is not one the provider can keep. It is cut for
	// the record, before the cleaning below, which also mends a letter that
	// the cut went through.
	if len(key) > MaxKey {
		key, readable = key[:MaxKey], false
	}
	// What PostgreSQL cannot store as text is not a request the provider can
	// read. It is cleaned for the record, so that the record still has a line.
	for _, value := range []*string{&key, &m.Channel, &m.Address, &m.Subject, &m.Text} {
		if clean := storable(*value); clean != *value {
			*value, readable = clean, false
		}
	}

	// 1. An outage. The provider is closed: it looks at nothing but the
	// channel, not at the key and not at whether the rest can be read, and
	// it answers at once.
	if channel && s.until(s.outage, m.Channel).After(arrived) {
		s.answer(ctx, w, arrived, m, key, Outage, http.StatusServiceUnavailable, noWait, false)
		return
	}
	if !readable || !channel || key == "" || m.Address == "" || m.Text == "" {
		s.answer(ctx, w, arrived, m, key, PermanentError, http.StatusBadRequest, noWait, true)
		return
	}

	// 2. A key that was accepted before gets its first answer again, whatever
	// the limit or the dice would say.
	result, status, found, err := s.known(ctx, key, m)
	if err != nil {
		http.Error(w, "the provider's database failed", http.StatusInternalServerError)
		return
	}
	if found {
		s.answer(ctx, w, arrived, m, key, result, status, noWait, true)
		return
	}

	// 3. A throttle, the injected faults and the limit. None of them leaves a
	// key behind.
	if until := s.until(s.throttle, m.Channel); until.After(arrived) {
		s.answer(ctx, w, arrived, m, key, Throttled, http.StatusTooManyRequests, until.Sub(arrived), true)
		return
	}
	dice := s.roll()
	switch {
	case dice < cfg.ThrottleRate:
		s.answer(ctx, w, arrived, m, key, Throttled, http.StatusTooManyRequests, time.Second, true)
		return
	case dice < cfg.ThrottleRate+cfg.RetryableRate:
		s.answer(ctx, w, arrived, m, key, RetryableError, http.StatusInternalServerError, noWait, true)
		return
	case dice < cfg.ThrottleRate+cfg.RetryableRate+cfg.PermanentRate:
		s.answer(ctx, w, arrived, m, key, PermanentError, http.StatusBadRequest, noWait, true)
		return
	}
	room := s.windows[m.Channel]
	if ok, wait := room.take(arrived); !ok {
		// A request with this key may have been accepted while this one was
		// on its way here. Then it is a repeat, and a repeat is never refused.
		result, status, found, err := s.known(ctx, key, m)
		if err != nil {
			http.Error(w, "the provider's database failed", http.StatusInternalServerError)
			return
		}
		if found {
			s.answer(ctx, w, arrived, m, key, result, status, noWait, true)
			return
		}
		s.answer(ctx, w, arrived, m, key, RateLimited, http.StatusTooManyRequests, wait, true)
		return
	}

	// Accepting is inserting the key. Of two requests that come together with
	// one key, one inserts and the other finds the key taken.
	lost := s.roll() < cfg.LostRate
	result, status, err = s.accept(ctx, arrived, m, key, lost)
	if err != nil {
		room.giveBack(arrived)
		http.Error(w, "the provider's database failed", http.StatusInternalServerError)
		return
	}
	if result != Accepted {
		// The limit counts acceptances, and this was none.
		room.giveBack(arrived)
	}
	s.pause()
	if lost && result == Accepted {
		// The provider has the message, and the sender never hears of it. The
		// answer is cut off after its first bytes. A connection that is
		// closed before any byte makes Go's own client send the request
		// again by itself, and the sender would not notice the loss.
		if hijacker, ok := w.(http.Hijacker); ok {
			if conn, _, err := hijacker.Hijack(); err == nil {
				_, _ = conn.Write([]byte("HTTP/1.1 "))
				_ = conn.Close()
				return
			}
		}
	}
	write(w, status, result)
}

// MaxBody is the longest body the provider reads, in bytes. What is longer
// is not read, so the provider does not know its channel either.
const MaxBody = 1 << 20

// MaxKey is the longest key the provider takes, in bytes; the id of a
// delivery has 36. The key is indexed, in the keys and in the record, and
// PostgreSQL refuses an index entry of more than about 2,700 bytes: without
// a limit a long key would be a 500 on every try and leave no line behind.
const MaxKey = 255

// storable returns a text as PostgreSQL can hold it: without a NUL, and with
// every byte that is not UTF-8 replaced.
func storable(text string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "\uFFFD")
}

// known says whether a key was accepted before, and what a request with it
// gets: the first answer again, or a conflict when it is another message.
func (s *Server) known(ctx context.Context, key string, m message) (result string, status int, found bool, err error) {
	var fingerprint string
	err = s.pool.QueryRow(ctx, "select fingerprint from accepted_keys where key = $1", key).Scan(&fingerprint)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", 0, false, nil
	case err != nil:
		return "", 0, false, err
	case fingerprint != m.fingerprint():
		return Conflict, http.StatusUnprocessableEntity, true, nil
	}
	return Replayed, http.StatusOK, true, nil
}

// accept inserts the key and writes the record in one transaction, so that
// no key exists without its line in the record.
func (s *Server) accept(ctx context.Context, arrived time.Time, m message, key string, lost bool) (result string, status int, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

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
	if _, err := tx.Exec(ctx,
		"insert into requests (arrived_at, channel, key, address, result, status, lost_response) values ($1, $2, $3, $4, $5, $6, $7)",
		arrived, m.Channel, key, m.Address, result, status, lost); err != nil {
		return "", 0, err
	}
	return result, status, tx.Commit(ctx)
}

// noWait is for an answer that carries no Retry-After.
const noWait time.Duration = 0

// answer is for a request that is not accepted now. It writes the line of the
// record first, so that the line is there whatever happens to the answer,
// then takes the time an answer takes, and then answers. wait is how long the
// sender is told to wait, counted from the arrival.
func (s *Server) answer(ctx context.Context, w http.ResponseWriter, arrived time.Time, m message, key, result string, status int, wait time.Duration, pause bool) {
	if _, err := s.pool.Exec(ctx,
		"insert into requests (arrived_at, channel, key, address, result, status) values ($1, $2, $3, $4, $5, $6)",
		arrived, m.Channel, key, m.Address, result, status); err != nil {
		http.Error(w, "the provider's database failed", http.StatusInternalServerError)
		return
	}
	if pause {
		s.pause()
	}
	if status == http.StatusTooManyRequests {
		// The time the answer took is over already. What is left is counted
		// from now, so that a date in the header has not passed on arrival.
		answered := s.now()
		w.Header().Set("Retry-After", s.retryAfter(answered, wait-answered.Sub(arrived)))
	}
	write(w, status, result)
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

// retryAfter writes how long to wait from the moment of the answer, as a
// number of seconds or as an HTTP date. Both are whole seconds and at least
// one. A date is rounded up, because one that was rounded down could lie in
// the past when it arrives; and it is taken a second back when the rounding
// would carry it past MaxRetryAfter, which the provider never exceeds.
func (s *Server) retryAfter(answered time.Time, wait time.Duration) string {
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
	at := answered.Add(wait)
	if rounded := at.Truncate(time.Second); !rounded.Equal(at) {
		at = rounded.Add(time.Second)
	}
	if at.Sub(answered) > MaxRetryAfter {
		at = at.Add(-time.Second)
	}
	return at.UTC().Format(http.TimeFormat)
}

// MaxControlSeconds is the longest outage or throttle a command can ask for:
// a day.
const MaxControlSeconds = 24 * 60 * 60

// control switches an outage or a throttle on for some seconds, for one
// channel or, without a channel, for both. Zero seconds switch it off.
func (s *Server) control(w http.ResponseWriter, r *http.Request, column string, controls map[string]time.Time) {
	var body struct {
		Channel string `json:"channel"`
		Seconds int    `json:"seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil ||
		body.Seconds < 0 || body.Seconds > MaxControlSeconds || (body.Channel != "" && body.Channel != SMS && body.Channel != Email) {
		http.Error(w, `want {"channel": "sms" or "email" or "", "seconds": 0 to 86400}`, http.StatusBadRequest)
		return
	}
	channels := []string{body.Channel}
	if body.Channel == "" {
		channels = []string{SMS, Email}
	}
	// Zero seconds end it, and the end is then no moment at all. Were it this
	// moment, a request that arrived a little earlier and is still being read
	// would find an end after its arrival, and be answered as in an outage
	// that nobody switched on.
	var until time.Time
	var stored *time.Time
	if body.Seconds > 0 {
		until = s.now().Add(time.Duration(body.Seconds) * time.Second)
		stored = &until
	}
	for _, channel := range channels {
		// column is one of two constants of this file, never a value of the request.
		if _, err := s.pool.Exec(r.Context(),
			"insert into controls (channel, "+column+") values ($1, $2) on conflict (channel) do update set "+column+" = excluded."+column,
			channel, stored); err != nil {
			http.Error(w, "the provider's database failed", http.StatusInternalServerError)
			return
		}
		s.mu.Lock()
		controls[channel] = until
		s.mu.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
}
