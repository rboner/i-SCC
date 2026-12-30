// Package api is the HTTP face of the backend: what a marketer's browser
// asks for. It reads requests and writes answers; what a request does is in
// internal/campaign.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// MaxBody is the longest body of a request, in bytes.
const MaxBody = 1 << 20

// DB is a pool.
type DB interface {
	campaign.DB
	campaign.Reader
}

// Server answers the requests. Use New.
type Server struct {
	db    DB
	ready func(context.Context) error
	log   *slog.Logger
	now   func() time.Time
}

// New returns the handler of the API. ready is what /readyz asks: it returns
// an error while the process should get no requests.
func New(db DB, ready func(context.Context) error, log *slog.Logger) http.Handler {
	s := &Server{db: db, ready: ready, log: log, now: time.Now}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/campaigns", s.create)
	mux.HandleFunc("GET /api/campaigns/{id}", s.read)
	mux.HandleFunc("PUT /api/campaigns/{id}/segment", s.segment)
	mux.HandleFunc("PUT /api/campaigns/{id}/content/{channel}", s.content)
	mux.HandleFunc("POST /api/campaigns/{id}/approve", s.approve)
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /readyz", s.readyz)

	// The port is open to the browser of this machine, and so to every page
	// that browser shows: a page of another site could send a POST here, and
	// approve a campaign, without asking first. A browser marks such a
	// request as coming from another site, and those are refused. A program
	// that is no browser sends no mark and is not held up, and neither is a
	// request that only reads.
	guard := http.NewCrossOriginProtection()
	guard.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusForbidden, map[string]string{"error": "a request that a page of another site sends is not taken"})
	}))
	return guard.Handler(mux)
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Brief string `json:"brief"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	id, err := campaign.Create(r.Context(), s.db, request.Brief)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) read(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	status, err := campaign.Read(r.Context(), s.db, id, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, status)
}

func (s *Server) segment(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	var request struct {
		segment.Segment
		Channels []string `json:"channels"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	version, sentence, err := campaign.SetSegment(r.Context(), s.db, id, request.Segment, request.Channels, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, map[string]any{"version": version, "rule": sentence})
}

func (s *Server) content(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	var request struct {
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	version, err := campaign.SetContent(r.Context(), s.db, id, r.PathValue("channel"), request.Subject, request.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, map[string]int64{"version": version})
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	var request struct {
		// Everyone has to be true when the audience is every customer.
		Everyone bool `json:"everyone"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	approval, err := campaign.Approve(r.Context(), s.db, id, request.Everyone, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, approval)
}

// healthz says that the process is up, and nothing more.
func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	answer(w, http.StatusOK, map[string]string{"status": "ok"})
}

// readyz says whether the process should get requests: whether what it
// depends on is there.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := s.ready(ctx); err != nil {
		answer(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	answer(w, http.StatusOK, map[string]string{"status": "ready"})
}

// id reads the id of the campaign from the path. A path that names none is
// a path to nothing.
func (s *Server) id(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		answer(w, http.StatusNotFound, map[string]string{"error": campaign.ErrNotFound.Error()})
		return 0, false
	}
	return id, true
}

// decode reads the body of a request as JSON into v. A body that is not one
// JSON value and nothing else, has a field v does not have, or is too long
// is a 400.
func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		answer(w, http.StatusBadRequest, map[string]string{"error": "the body of the request cannot be read: " + err.Error()})
		return false
	}
	// Only the end of the body may follow. More says nothing about that: it
	// is false before a brace or a bracket too, and when reading fails.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		answer(w, http.StatusBadRequest, map[string]string{"error": "the body of the request holds more than one JSON value"})
		return false
	}
	return true
}

// fail answers with the status of an error. What the caller can do something
// about is said in words; anything else is logged, and the caller is told
// only that it failed.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *campaign.Invalid
	switch {
	case errors.As(err, &invalid):
		answer(w, http.StatusUnprocessableEntity, map[string]any{"error": "the request cannot be taken as it is", "problems": invalid.Problems})
	case errors.Is(err, campaign.ErrNotFound):
		answer(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, campaign.ErrApproved):
		answer(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, campaign.ErrEmpty), errors.Is(err, campaign.ErrEveryone):
		answer(w, http.StatusUnprocessableEntity, map[string]any{"error": "the campaign cannot be approved as it is", "problems": []string{err.Error()}})
	default:
		s.log.Error("a request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		answer(w, http.StatusInternalServerError, map[string]string{"error": "the request failed; the log of the server says why"})
	}
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// When this fails the answer is on its way already, and there is nobody
	// left to tell.
	_ = json.NewEncoder(w).Encode(body)
}
