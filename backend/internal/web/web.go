// Package web serves the page: the files that the frontend was built to, on
// the address of the API, so that a browser has one address for both.
package web

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// policy is what the page may load: its own files, and nothing from another
// place. The styles are put into the page while it runs, by the library the
// page is made with, so those are allowed inside it. No other page may hold
// this one in a frame, where a click could be led onto "send".
const policy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// Handler answers with the files of the page, and passes on to the API what
// is the API's. A path that is no file is a page of its own to the browser,
// which finds out by itself what to show: it gets index.html.
func Handler(files fs.FS, api http.Handler) http.Handler {
	static := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ofTheAPI(r.URL.Path) || r.Method != http.MethodGet && r.Method != http.MethodHead {
			api.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "assets" || strings.HasPrefix(name, "assets/") {
			// The name of such a file holds a hash of what is in it. One
			// that is gone is missing, and not the page.
			if info, err := fs.Stat(files, name); err != nil || info.IsDir() {
				http.NotFound(w, r)
				return
			}
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
			static.ServeHTTP(w, r)
			return
		}
		// Asked for again every time, so that a new build is seen.
		h.Set("Cache-Control", "no-cache")
		// Not by the file server: it sends whoever asks for index.html by its
		// name to another path.
		page, err := fs.ReadFile(files, "index.html")
		if err != nil {
			http.Error(w, "the page is missing", http.StatusInternalServerError)
			return
		}
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(page))
	})
}

func ofTheAPI(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/") || p == "/healthz" || p == "/readyz" || p == "/metrics"
}
