package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func newTestHandler(ready error, web fstest.MapFS) http.Handler {
	o := Options{
		Logger: slog.New(slog.DiscardHandler),
		Ready:  func(context.Context) error { return ready },
	}
	if web != nil {
		o.Web = web
	}
	return NewHandler(o)
}

func do(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, localRequest(method, target, nil))
	return rec
}

func TestHealth(t *testing.T) {
	tests := []struct {
		name   string
		ready  error
		path   string
		status int
		body   string
	}{
		{"healthz", nil, "/healthz", 200, `{"status":"ok"}`},
		{"healthz ignores the database", errors.New("db down"), "/healthz", 200, `{"status":"ok"}`},
		{"readyz ok", nil, "/readyz", 200, `{"status":"ok"}`},
		{"readyz down", errors.New("schema version 0, want 1"), "/readyz", 503, `{"status":"unavailable"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(newTestHandler(tt.ready, nil), http.MethodGet, tt.path)
			if rec.Code != tt.status || strings.TrimSpace(rec.Body.String()) != tt.body {
				t.Errorf("got %d %s, want %d %s", rec.Code, rec.Body, tt.status, tt.body)
			}
			if strings.Contains(rec.Body.String(), "schema") {
				t.Error("readyz leaked the internal reason")
			}
		})
	}
}

func TestAPINotFound(t *testing.T) {
	rec := do(newTestHandler(nil, nil), http.MethodGet, "/api/v1/nope")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("content type %q", rec.Header().Get("Content-Type"))
	}
}

func TestSecurityHeaders(t *testing.T) {
	rec := do(newTestHandler(nil, nil), http.MethodGet, "/healthz")
	for k, want := range map[string]string{"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Referrer-Policy": "no-referrer"} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestWeb(t *testing.T) {
	web := fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	h := newTestHandler(nil, web)
	tests := []struct {
		path   string
		status int
		body   string
	}{
		{"/", 200, "<html>app</html>"},
		{"/assets/app.js", 200, "console.log(1)"},
		{"/people", 200, "<html>app</html>"},     // client-side route
		{"/people/42", 200, "<html>app</html>"},  // nested client-side route
		{"/assets/missing.js", 404, "not found"}, // missing asset is a real 404
	}
	for _, tt := range tests {
		rec := do(h, http.MethodGet, tt.path)
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.body) {
			t.Errorf("GET %s = %d %q, want %d containing %q", tt.path, rec.Code, rec.Body, tt.status, tt.body)
		}
	}
	if rec := do(h, http.MethodPost, "/"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST / = %d", rec.Code)
	}
}

func TestWebNotBuilt(t *testing.T) {
	rec := do(newTestHandler(nil, nil), http.MethodGet, "/")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "not built") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

// localRequest is a test request for localhost: the server refuses plain HTTP
// for other hosts (httpsOnly), and these tests are about everything else.
func localRequest(method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, target, body)
	r.Host = "localhost"
	return r
}
