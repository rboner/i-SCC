// Package provider is the mock of the service that delivers an SMS or an
// e-mail. It stands in for a third party, so the sending code knows it only
// through docs/provider-contract.md, and it keeps a record of its own that
// the sending code can be checked against.
//
// A request goes through request.go, which reads it, decide.go, which follows
// the order of the contract, record.go, which writes it down, and answer.go.
package provider

import (
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The channels.
const (
	SMS   = "sms"
	Email = "email"
)

// Server answers the requests. Use New.
type Server struct {
	pool *pgxpool.Pool
	cfg  Config
	log  *slog.Logger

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
		log:      slog.Default(),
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

// ServeHTTP is the whole provider: one path for messages, two for the
// commands, and one that says it is up.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/messages":
		s.handleMessage(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/control/outage":
		s.handleControl(w, r, "outage_until", s.outage)
	case r.Method == http.MethodPost && r.URL.Path == "/control/throttle":
		s.handleControl(w, r, "throttle_until", s.throttle)
	case r.Method == http.MethodGet && r.URL.Path == "/healthz":
		w.WriteHeader(http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}

// databaseFailed answers when the provider's own database does not work.
// The sender is not told why, the log is.
func (s *Server) databaseFailed(w http.ResponseWriter, err error) {
	s.log.Error("the provider's database failed", "error", err)
	http.Error(w, "the provider's database failed", http.StatusInternalServerError)
}
