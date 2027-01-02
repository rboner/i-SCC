package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rboner/i-SCC/backend/internal/web"
)

func TestThePageAndTheAPI(t *testing.T) {
	files := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>the page</title>")},
		"assets/index-abc1.js": {Data: []byte("console.log('the script')")},
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "the API was asked for "+r.URL.Path)
	})
	handler := web.Handler(files, api)
	// Word for word: whatever is taken out of it lets the page load from, or
	// be shown in, another place.
	const policy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	for _, c := range []struct {
		method, path string
		status       int
		body, cache  string
	}{
		{"GET", "/", http.StatusOK, "the page", "no-cache"},
		{"HEAD", "/", http.StatusOK, "", "no-cache"},
		{"HEAD", "/assets/index-abc1.js", http.StatusOK, "", "public, max-age=31536000, immutable"},
		{"GET", "/kampanya/7", http.StatusOK, "the page", "no-cache"},
		{"GET", "/index.html", http.StatusOK, "the page", "no-cache"},
		{"GET", "/apis", http.StatusOK, "the page", "no-cache"},
		{"GET", "/assets/index-abc1.js", http.StatusOK, "the script", "public, max-age=31536000, immutable"},
		{"GET", "/assets/index-old.js", http.StatusNotFound, "not found", ""},
		{"GET", "/assets/", http.StatusNotFound, "not found", ""},
		{"GET", "/api/campaigns/7", http.StatusTeapot, "for /api/campaigns/7", ""},
		{"GET", "/api", http.StatusTeapot, "for /api", ""},
		{"POST", "/", http.StatusTeapot, "for /", ""},
		{"GET", "/healthz", http.StatusTeapot, "for /healthz", ""},
		{"GET", "/readyz", http.StatusTeapot, "for /readyz", ""},
		{"GET", "/metrics", http.StatusTeapot, "for /metrics", ""},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.body) || w.Header().Get("Cache-Control") != c.cache {
			t.Errorf("%s %s: %d, cache %q, %q; want %d, %q, %q", c.method, c.path, w.Code, w.Header().Get("Cache-Control"), w.Body, c.status, c.cache, c.body)
		}
		// What the API answers has headers of its own.
		want := http.Header{}
		if c.status != http.StatusTeapot {
			want = http.Header{"Content-Security-Policy": {policy}, "X-Content-Type-Options": {"nosniff"}, "Referrer-Policy": {"no-referrer"}}
		}
		for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy"} {
			if got := w.Header().Get(name); got != want.Get(name) {
				t.Errorf("%s %s: %s is %q, want %q", c.method, c.path, name, got, want.Get(name))
			}
		}
	}
}
