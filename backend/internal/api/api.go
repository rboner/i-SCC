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
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/content"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/metrics"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// MaxBody is the longest body of a request, in bytes.
const MaxBody = 1 << 20

// DB is a pool.
type DB interface {
	campaign.Pool
	metrics.Querier
}

// Mode is what a page has to say about who writes for it.
type Mode struct {
	// LLM is mock or real.
	LLM string `json:"llm_mode"`
	// KeySet says that there is a key, whatever the mode: in the mode mock
	// it is not used, and whoever set it may think that it is.
	KeySet bool `json:"key_set"`
}

// Models are who reads a brief and who writes a text.
type Models struct {
	Reader campaign.Asker
	Author campaign.Author
	Mode   Mode
}

// Server answers the requests. Use New.
type Server struct {
	db    DB
	by    Models
	ready func(context.Context) error
	log   *slog.Logger
	now   func() time.Time
}

// New returns the handler of the API. ready is what /readyz asks: it returns
// an error while the process should get no requests. hosts are the names the
// API is reached under, next to localhost, 127.0.0.1 and ::1.
func New(db DB, by Models, ready func(context.Context) error, log *slog.Logger, hosts ...string) http.Handler {
	s := &Server{db: db, by: by, ready: ready, log: log, now: time.Now}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/campaigns", s.create)
	mux.HandleFunc("GET /api/campaigns", s.list)
	mux.HandleFunc("GET /api/campaigns/{id}", s.read)
	mux.HandleFunc("GET /api/campaigns/{id}/reach", s.reach)
	mux.HandleFunc("GET /api/campaigns/{id}/progress", s.progress)
	mux.HandleFunc("PUT /api/campaigns/{id}/brief", s.brief)
	mux.HandleFunc("POST /api/campaigns/{id}/audience", s.audience)
	mux.HandleFunc("POST /api/campaigns/{id}/phrases/{index}/drop", s.dropPhrase)
	mux.HandleFunc("PUT /api/campaigns/{id}/segment", s.segment)
	mux.HandleFunc("PUT /api/campaigns/{id}/content/{channel}", s.content)
	mux.HandleFunc("POST /api/campaigns/{id}/content/{channel}/generate", s.generate)
	mux.HandleFunc("POST /api/campaigns/{id}/review", s.review)
	mux.HandleFunc("POST /api/campaigns/{id}/approve", s.approve)
	mux.HandleFunc("GET /api/mode", func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, s.by.Mode) })
	mux.HandleFunc("GET /api/catalog", s.catalog)
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("GET /metrics", s.metrics)

	// The port is open to the browser of this machine, and so to every page
	// that browser shows: a page of another site could send a POST here, and
	// approve a campaign, without asking first. A browser marks such a
	// request as coming from another site, and those are refused. A program
	// that is no browser sends no mark and is not held up, and neither is a
	// request that only reads.
	guard := http.NewCrossOriginProtection()
	guard.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		refuse(w, http.StatusForbidden, "other_site", "a request that a page of another site sends is not taken")
	}))
	guarded := guard.Handler(mux)

	// That guard compares where a request comes from with the name it was
	// sent to, and a page can make the two agree: it is loaded under a name
	// of its own, the name is then pointed at this machine, and the browser
	// sends the page's next request here, with that name as both. So a
	// request has to be sent to a name the API is known to have.
	served := map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}
	for _, host := range hosts {
		if host = hostname(host); host != "" {
			served[host] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Health and the numbers are asked by whatever looks after the
		// process, under whatever name it knows it by, and tell nothing
		// about a campaign or a customer.
		if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" && r.URL.Path != "/metrics" && !served[hostname(r.Host)] {
			refuse(w, http.StatusForbidden, "other_name", "the API is not served under the name this request was sent to")
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

// hostname returns the name in a Host header: without its port, in small
// letters, and without the dot a full name may end in.
func hostname(host string) string {
	host = strings.TrimSpace(host)
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.ToLower(strings.TrimSuffix(host, "."))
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

func (s *Server) progress(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	p, err := campaign.ReadProgress(r.Context(), s.db, id, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, p)
}

// metrics tells what the database says about all campaigns together. A
// worker has the numbers of its own calls and of the dead letter queues.
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	numbers, err := metrics.Database(r.Context(), s.db, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", metrics.ContentType)
	if err := metrics.Write(w, numbers); err != nil {
		s.log.Warn("the metrics were not sent", "error", err)
	}
}

func (s *Server) brief(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	var request struct {
		Brief string `json:"brief"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	if err := campaign.SetBrief(r.Context(), s.db, id, request.Brief); err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, map[string]int64{"id": id})
}

// audience has the brief read. It takes as long as the model does, which
// can be a minute.
func (s *Server) audience(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	var request struct {
		// Fresh asks the model again, also when there is an answer to this
		// brief already.
		Fresh bool `json:"fresh"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	reading, err := campaign.ReadBrief(r.Context(), s.db, s.by.Reader, id, request.Fresh, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, reading)
}

func (s *Server) dropPhrase(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		refuse(w, http.StatusNotFound, "not_found", "there is no such phrase")
		return
	}
	var request struct {
		// Version is the audience the phrase was seen in.
		Version int64 `json:"version"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	version, view, err := campaign.DropPhrase(r.Context(), s.db, id, request.Version, index, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, struct {
		Version int64 `json:"version"`
		campaign.View
	}{version, view})
}

func (s *Server) segment(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	var request struct {
		segment.Segment
		Channels []string `json:"channels"`
		// Offer is left out when it stays as it is.
		Offer *audience.Offer `json:"offer"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	version, sentence, err := campaign.SetSegment(r.Context(), s.db, id, request.Segment, request.Channels, request.Offer, s.now())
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
	version, err := campaign.SetContent(r.Context(), s.db, id, r.PathValue("channel"), request.Subject, request.Body, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, map[string]int64{"version": version})
}

// review works out what the campaign would send now, and keeps it for the
// approval.
func (s *Server) review(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	var request struct {
		// Everyone has to be true when the audience is every customer or nearly.
		Everyone bool `json:"everyone"`
		// Version is the audience that was looked at. It may be left out.
		Version int64 `json:"version"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	review, err := campaign.OpenReview(r.Context(), s.db, id, request.Version, request.Everyone, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusCreated, review)
}

// reach counts the people of the audience as it is.
func (s *Server) reach(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	reach, err := campaign.ReadReach(r.Context(), s.db, id, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, reach)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	all, err := campaign.List(r.Context(), s.db)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, map[string]any{"campaigns": all})
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	var request struct {
		// Review is the one that the marketer has seen.
		Review int64 `json:"review"`
		// Accepted says that they accept everything it lists.
		Accepted bool `json:"accepted"`
	}
	if !s.decode(w, r, &request) {
		return
	}
	approval, err := campaign.Approve(r.Context(), s.db, id, request.Review, request.Accepted, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, approval)
}

// catalog tells a page what it can offer: the values of an attribute, the
// highest numbers of a rule, and what a text is measured by. What the server says about a text is what
// counts; a page only counts along.
func (s *Server) catalog(w http.ResponseWriter, _ *http.Request) {
	values := map[string][]string{}
	for _, field := range catalog.Fields() {
		values[field] = catalog.Values(field)
	}
	answer(w, http.StatusOK, map[string]any{"values": values, "brief": campaign.MaxBrief, "most": map[string]int{
		"age": segment.MaxAge, "within_days": segment.MaxWindowDays, "min_count": segment.MaxCount,
	}, "text": map[string]any{
		"sms": content.MaxSMS, "subject": content.MaxSubject, "first_name": content.FirstName, "neutral": content.Neutral, "opt_out": content.OptOut, "store": content.Store}})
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
		refuse(w, http.StatusServiceUnavailable, "not_ready", err.Error())
		return
	}
	answer(w, http.StatusOK, map[string]string{"status": "ready"})
}

// id reads the id of the campaign from the path. A path that names none is
// a path to nothing.
func (s *Server) id(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		refuse(w, http.StatusNotFound, "not_found", campaign.ErrNotFound.Error())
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
		refuse(w, http.StatusBadRequest, "unreadable", "the body of the request cannot be read: "+err.Error())
		return false
	}
	// Only the end of the body may follow. More says nothing about that: it
	// is false before a brace or a bracket too, and when reading fails.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		refuse(w, http.StatusBadRequest, "unreadable", "the body of the request holds more than one JSON value")
		return false
	}
	return true
}

// fail answers with the status of an error. What the caller can do something
// about is said in words; anything else is logged, and the caller is told
// only that it failed. The code is for a page, which has its own words for
// each of them, in the language of the person who reads it.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var invalid *campaign.Invalid
	var noAnswer *campaign.NoAnswer
	var status *llm.StatusError
	var changed *campaign.Changed
	conflict := func(code string) {
		refuse(w, http.StatusConflict, code, err.Error())
	}
	notYet := func(code string) {
		answer(w, http.StatusUnprocessableEntity, map[string]any{"error": "the campaign cannot be approved as it is", "code": code, "problems": []string{err.Error()}})
	}
	switch {
	case errors.As(err, &changed):
		answer(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "changed", "changed": map[string]any{
			"left": changed.Left, "left_count": changed.LeftCount, "joined": changed.Joined, "joined_count": changed.JoinedCount, "texts": changed.Texts, "edited": changed.Edited, "everyone": changed.Everyone, "everyone_now": changed.EveryoneNow}})
	case errors.As(err, &invalid):
		code := "invalid"
		if invalid.OfText {
			code = "faulty_text"
		}
		answer(w, http.StatusUnprocessableEntity, map[string]any{"error": "the request cannot be taken as it is", "code": code, "problems": invalid.Problems})
	case errors.Is(err, campaign.ErrNotFound):
		refuse(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, campaign.ErrApproved):
		conflict("approved")
	case errors.Is(err, campaign.ErrApprovedOther):
		conflict("approved_other")
	case errors.Is(err, campaign.ErrMoved):
		conflict("moved")
	case errors.Is(err, campaign.ErrWriting):
		conflict("writing")
	case errors.Is(err, campaign.ErrReviewOver):
		conflict("review_over")
	case errors.Is(err, campaign.ErrEmpty):
		notYet("nobody")
	case errors.Is(err, campaign.ErrEveryone):
		notYet("everyone")
	case errors.Is(err, campaign.ErrNotAccepted):
		notYet("not_accepted")
	case r.Context().Err() != nil:
		// The caller went away, or the server is stopping, and what was
		// under way was given up. That is no fault, and nobody reads the answer.
		s.log.Info("a request was given up", "method", r.Method, "path", r.URL.Path, "error", r.Context().Err())
		refuse(w, http.StatusServiceUnavailable, "given_up", "the request was given up")
	case errors.As(err, &noAnswer) && errors.As(err, &status) && (status.Status == http.StatusUnauthorized || status.Status == http.StatusForbidden):
		s.log.Error("Claude does not take the key", "method", r.Method, "path", r.URL.Path, "error", err)
		refuse(w, http.StatusBadGateway, "key_refused", "Claude does not take the key of this server; to try again does not help")
	case errors.As(err, &noAnswer):
		s.log.Error("Claude did not answer", "method", r.Method, "path", r.URL.Path, "error", err)
		refuse(w, http.StatusBadGateway, "no_answer", "Claude did not answer; try again in a moment")
	default:
		s.log.Error("a request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		refuse(w, http.StatusInternalServerError, "failed", "the request failed; the log of the server says why")
	}
}

// refuse answers with an error: a sentence for a person, and one word for a
// page or a program to go by.
func refuse(w http.ResponseWriter, status int, code, sentence string) {
	answer(w, status, map[string]string{"error": sentence, "code": code})
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// When this fails the answer is on its way already, and there is nobody
	// left to tell.
	_ = json.NewEncoder(w).Encode(body)
}
