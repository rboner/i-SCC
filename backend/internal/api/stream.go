package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// generate has a text written and sends it while it is written, as
// server-sent events:
//
//	delta   {"field": "body", "text": "..."}      letters that were added
//	repair  {"reasons": ["..."]}                  what was sent is void, and it is written again
//	final   the text as it was stored             always the last one
//
// It is a POST, because it begins something: a GET would get past the guard
// against other sites, and a browser repeats one by itself.
//
// The text is written to its end also when nobody listens any more. Whoever
// loads the page again finds it in the campaign, as being written or as done.
func (s *Server) generate(w http.ResponseWriter, r *http.Request) {
	id, ok := s.id(w, r)
	if !ok {
		return
	}
	writing, err := campaign.StartWriting(r.Context(), s.db, id, r.PathValue("channel"), s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}

	// Every event is taken below, also when nobody listens any more, so the
	// writing never waits for longer than one write to a page takes.
	events := make(chan writer.Event, 64)
	type end struct {
		written campaign.Written
		err     error
	}
	ended := make(chan end, 1)
	go func() {
		written, err := writing.Finish(context.WithoutCancel(r.Context()), s.db, s.by.Author, func(e writer.Event) { events <- e })
		close(events)
		ended <- end{written, err}
	}()
	page := s.newStream(w)
	for e := range events {
		page.send(e.Kind, e)
	}
	last := <-ended
	if last.err != nil {
		// The answer has begun and has a status already, so the error is
		// told in the last event, in words that say nothing about the inside.
		s.log.Error("a text was not written", "path", r.URL.Path, "error", last.err)
		switch {
		case last.written.Reason != "":
		case last.written.Outcome == writer.Faulty:
			last.written.Reason = "the correction of the text could not be asked for; the log of the server says why"
		default:
			last.written.Reason = "the text could not be written; the log of the server says why"
		}
	}
	page.send("final", last.written)
	page.end()
}

// stream sends server-sent events to one page.
type stream struct {
	w     http.ResponseWriter
	flush *http.ResponseController
	log   *slog.Logger
	gone  bool // nobody reads any more
}

// newStream sends the headers, before there is an event.
func (s *Server) newStream(w http.ResponseWriter) *stream {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // a proxy in between must not collect it
	w.WriteHeader(http.StatusOK)
	page := &stream{w: w, flush: http.NewResponseController(w), log: s.log}
	_ = page.flush.Flush()
	return page
}

func (p *stream) send(event string, data any) {
	if p.gone {
		return
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		p.log.Error("an event cannot be sent", "event", event, "error", err)
		return
	}
	// A page that does not read is given five seconds, and is gone then.
	_ = p.flush.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = fmt.Fprintf(p.w, "event: %s\ndata: %s\n\n", event, encoded)
	p.gone = err != nil || p.flush.Flush() != nil
}

// end takes the time limit of the last write off the connection. It belongs to
// the connection and not to the request: the page asks for the next thing on
// the same one, and the answer to that could not be written any more.
func (p *stream) end() {
	if !p.gone {
		_ = p.flush.SetWriteDeadline(time.Time{})
	}
}
