package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/tokenkitty/tokenkitty/collector/config"
)

// fakeServer accepts the code ENR-GOOD and records enroll requests.
type fakeServer struct {
	mu   sync.Mutex
	reqs []map[string]string
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/api/v1/enroll":
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		n := len(f.reqs)
		f.mu.Unlock()
		if req["enroll_code"] != "ENR-GOOD" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_enroll_code","message":"enrollment code is invalid, expired or used up"}}`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"device_id":"dev-` + string(rune('0'+n)) + `","device_token":"tk_dev_secret"}`))
	case "/api/v1/device":
		if r.Header.Get("Authorization") != "Bearer tk_dev_secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"device_id":"dev-1","enrolled_at":"2026-11-30T12:00:00Z"}`))
	default:
		http.NotFound(w, r)
	}
}

func TestEnroll(t *testing.T) {
	fake := &fakeServer{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	var out, errOut bytes.Buffer
	d := testDeps(&out, &errOut)
	d.configDir = t.TempDir()
	ctx := context.Background()
	args := []string{"enroll", "--server", srv.URL + "/", "--code", "ENR-GOOD", "--email", "dev@example.com"}

	if code := run(ctx, args, d); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Enrolled this machine") {
		t.Errorf("output: %s", out.String())
	}

	cfg, err := config.Load(config.Path(d.configDir))
	if err != nil || cfg.Server != srv.URL || cfg.DeviceID != "dev-1" || cfg.DeviceToken != "tk_dev_secret" {
		t.Fatalf("saved config %+v, %v", cfg, err)
	}

	req := fake.reqs[0]
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(req["hostname_hash"]) || strings.Contains(strings.ToLower(req["hostname_hash"]), "laptop") {
		t.Errorf("hostname sent as %q, want a hash", req["hostname_hash"])
	}
	if req["os"] != runtime.GOOS || req["email"] != "dev@example.com" {
		t.Errorf("request %v", req)
	}

	// enrolling again needs --force
	errOut.Reset()
	if code := run(ctx, args, d); code != 1 || !strings.Contains(errOut.String(), "already enrolled") {
		t.Errorf("second enroll: %d %s", code, errOut.String())
	}
	if code := run(ctx, append(args, "--force"), d); code != 0 {
		t.Errorf("enroll --force: %d %s", code, errOut.String())
	}
}

func TestEnrollErrors(t *testing.T) {
	srv := httptest.NewServer(&fakeServer{})
	defer srv.Close()
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"bad code", []string{"--server", srv.URL, "--code", "ENR-BAD", "--email", "dev@example.com"}, "invalid, expired or used up"},
		{"missing email", []string{"--server", srv.URL, "--code", "ENR-GOOD"}, "all required"},
		{"bad url", []string{"--server", "tokenkitty.example.com", "--code", "ENR-GOOD", "--email", "dev@example.com"}, "invalid server URL"},
		{"extra argument", []string{"--server", srv.URL, "--code", "ENR-GOOD", "--email", "dev@example.com", "now"}, "unexpected argument"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			d := testDeps(&out, &errOut)
			d.configDir = t.TempDir()
			if code := run(context.Background(), append([]string{"enroll"}, tt.args...), d); code != 1 || !strings.Contains(errOut.String(), tt.want) {
				t.Errorf("got %d %q, want 1 containing %q", code, errOut.String(), tt.want)
			}
			if _, err := config.Load(config.Path(d.configDir)); err == nil {
				t.Error("config saved after a failed enrollment")
			}
		})
	}
}

func TestHostnameHash(t *testing.T) {
	a := hostnameHash(func() (string, error) { return "Dev-Laptop", nil })
	b := hostnameHash(func() (string, error) { return " dev-laptop ", nil })
	if a == "" || a != b {
		t.Errorf("hashes %q %q should match", a, b)
	}
	if got := hostnameHash(func() (string, error) { return "", nil }); got != "" {
		t.Errorf("empty hostname hashed to %q", got)
	}
}
