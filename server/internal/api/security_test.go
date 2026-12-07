package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "localhost:8080": true, "LOCALHOST.": true, "app.localhost:5173": true,
		"127.0.0.1": true, "127.0.0.1:8080": true, "[::1]:8080": true, "127.8.9.10": true,
		"tokenkitty.example.com": false, "10.0.0.5:8080": false, "192.168.1.3": false, "localhost.example.com": false, "": false,
	} {
		if got := isLoopbackHost(host); got != want {
			t.Errorf("isLoopbackHost(%q) = %v", host, got)
		}
	}
}

// TestHTTPSOnly: plain HTTP from another machine is refused; TLS, a TLS proxy,
// localhost and health checks are served (M5.2).
func TestHTTPSOnly(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	cases := []struct {
		name, host, path, proto string
		insecure                bool
		want                    int
	}{
		{"plain http from the network", "tokenkitty.example.com", "/api/v1/me", "", false, 403},
		{"plain http, dashboard", "10.0.0.5:8080", "/", "", false, 403},
		{"behind a TLS proxy", "tokenkitty.example.com", "/api/v1/me", "https", false, 418},
		{"proxy over plain http", "tokenkitty.example.com", "/api/v1/me", "http", false, 403},
		{"localhost", "localhost:8080", "/api/v1/me", "", false, 418},
		{"loopback address", "127.0.0.1:8080", "/", "", false, 418},
		{"health check", "10.0.0.5:8080", "/readyz", "", false, 418},
		{"insecure dev", "10.0.0.5:8080", "/api/v1/me", "", true, 418},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		r.Host = tc.host
		if tc.proto != "" {
			r.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		rec := httptest.NewRecorder()
		httpsOnly(tc.insecure, ok).ServeHTTP(rec, r)
		if rec.Code != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, rec.Code, tc.want)
		}
		if tc.want == 403 && !strings.Contains(rec.Body.String(), "https_required") {
			t.Errorf("%s: body %s", tc.name, rec.Body)
		}
	}
}

func TestHSTSAndCSP(t *testing.T) {
	h := NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }})
	web := localRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, web)
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("dashboard CSP %q", csp)
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS over plain http")
	}
	api := localRequest("GET", "/api/v1/nope", nil)
	api.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, api)
	if rec.Header().Get("Strict-Transport-Security") != "max-age=31536000" || rec.Header().Get("Content-Security-Policy") != "" ||
		rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("api headers %v", rec.Header())
	}
}

func TestRateLimiter(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	l := newRateLimiter(2, time.Minute)
	l.now = func() time.Time { return now }
	for i, want := range []bool{true, true, false} {
		if ok, _ := l.allow("a"); ok != want {
			t.Errorf("request %d: %v", i+1, ok)
		}
	}
	if ok, _ := l.allow("b"); !ok {
		t.Error("keys share a limit")
	}
	now = now.Add(30 * time.Second)
	if ok, wait := l.allow("a"); ok || wait != 30*time.Second {
		t.Errorf("still limited: %v %v", ok, wait)
	}
	now = now.Add(31 * time.Second)
	if ok, _ := l.allow("a"); !ok {
		t.Error("a new window is not allowed")
	}
}

// TestDeviceRateLimits: a device can send 60 batches a minute, then gets 429
// with Retry-After; another device is not affected. Enrollment is limited per
// client address.
func TestDeviceRateLimits(t *testing.T) {
	f := &fakeIngest{}
	h := NewHandler(Options{
		Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil },
		Devices: &fakeDevices{devices: map[string]store.Device{
			auth.Hash(ingestToken):       {ID: "dev-1", ActorID: "actor-1"},
			auth.Hash(ingestToken + "2"): {ID: "dev-2", ActorID: "actor-2"},
		}},
		Ingest: f,
	})
	body := eventsBody(testEvent("a"))
	for i := 1; i <= 61; i++ {
		rec := sendEvents(h, ingestToken, body, false)
		if i <= 60 && rec.Code != 200 {
			t.Fatalf("batch %d: %d", i, rec.Code)
		}
		if i == 61 && (rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "") {
			t.Errorf("batch 61: %d %v", rec.Code, rec.Header())
		}
	}
	if rec := sendEvents(h, ingestToken+"2", body, false); rec.Code != 200 {
		t.Errorf("another device: %d", rec.Code)
	}

	var last int
	for i := 0; i < 31; i++ {
		r := localRequest("POST", "/api/v1/enroll", strings.NewReader(`{}`))
		r.RemoteAddr = "203.0.113.9:5555"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		last = rec.Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("31st enroll: %d", last)
	}
}
