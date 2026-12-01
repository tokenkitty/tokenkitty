package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// startServer runs the real server against the test database and returns its
// base URL and environment. It needs TOKENKITTY_TEST_DATABASE_URL (task test:db).
func startServer(t *testing.T, extraEnv ...string) (string, func(string) string) {
	t.Helper()
	dbURL := os.Getenv("TOKENKITTY_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TOKENKITTY_TEST_DATABASE_URL not set")
	}
	// start from an empty database; the server migrates it up again
	if err := store.MigrateDown(dbURL); err != nil {
		t.Fatalf("reset: %v", err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	env := map[string]string{"DATABASE_URL": dbURL, "TOKENKITTY_LISTEN_ADDR": addr}
	for i := 0; i+1 < len(extraEnv); i += 2 {
		env[extraEnv[i]] = extraEnv[i+1]
	}
	getenv := func(k string) string { return env[k] }
	ctx, stop := context.WithCancel(context.Background())
	var logs bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- Run(ctx, []string{"serve"}, getenv, &logs, &logs) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("server did not shut down")
		}
	})

	deadline := time.Now().Add(30 * time.Second)
	for Run(context.Background(), []string{"healthcheck"}, getenv, io.Discard, io.Discard) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("server never became ready; logs:\n%s", logs.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	return "http://" + addr, getenv
}

func adminRun(t *testing.T, getenv func(string) string, args ...string) (string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(context.Background(), append([]string{"admin"}, args...), getenv, &out, &errOut)
	return out.String() + errOut.String(), code
}

func enroll(t *testing.T, base, code, email string) (int, map[string]string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"enroll_code": code, "email": email, "os": "windows", "collector_version": "0.0.0-test"})
	resp, err := http.Post(base+"/api/v1/enroll", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out := map[string]string{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func whoami(t *testing.T, base, token string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, base+"/api/v1/device", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// TestEnrollmentFlow is the M1.2 acceptance path: an admin creates a code, a
// machine enrolls, its token works, and after revocation it gets 401.
func TestEnrollmentFlow(t *testing.T) {
	base, getenv := startServer(t)

	out, status := adminRun(t, getenv, "create-enroll-code", "--uses", "1", "--expires", "1d", "--label", "e2e")
	if status != 0 {
		t.Fatalf("create-enroll-code: %d %s", status, out)
	}
	code := regexp.MustCompile(`ENR(-[0-9A-Z]{5}){4}`).FindString(out)
	if code == "" {
		t.Fatalf("no code in output:\n%s", out)
	}

	httpStatus, res := enroll(t, base, strings.ToLower(code), "Dev@Example.com")
	if httpStatus != http.StatusCreated || res["device_id"] == "" || !strings.HasPrefix(res["device_token"], "tk_dev_") {
		t.Fatalf("enroll: %d %v", httpStatus, res)
	}
	if got := whoami(t, base, res["device_token"]); got != http.StatusOK {
		t.Errorf("whoami with new token = %d", got)
	}

	// the code was single-use
	if httpStatus, _ := enroll(t, base, code, "other@example.com"); httpStatus != http.StatusBadRequest {
		t.Errorf("second use of a single-use code = %d", httpStatus)
	}

	if out, status := adminRun(t, getenv, "list-devices"); status != 0 || !strings.Contains(out, res["device_id"]) || !strings.Contains(out, "dev@example.com") {
		t.Errorf("list-devices: %d\n%s", status, out)
	}
	if out, status := adminRun(t, getenv, "revoke-device", res["device_id"]); status != 0 {
		t.Fatalf("revoke-device: %d %s", status, out)
	}
	if got := whoami(t, base, res["device_token"]); got != http.StatusUnauthorized {
		t.Errorf("whoami after revoke = %d, want 401", got)
	}
}

func TestAdminErrors(t *testing.T) {
	getenv := func(string) string { return "" }
	tests := []struct {
		args []string
		code int
	}{
		{[]string{"admin"}, 0},
		{[]string{"admin", "help"}, 0},
		{[]string{"admin", "frobnicate"}, 2},
		{[]string{"admin", "list-devices"}, 1}, // no DATABASE_URL
	}
	for _, tt := range tests {
		if got := Run(context.Background(), tt.args, getenv, io.Discard, io.Discard); got != tt.code {
			t.Errorf("Run(%v) = %d, want %d", tt.args, got, tt.code)
		}
	}
}

func TestParseLifetime(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		bad  bool
	}{
		{in: "7d", want: 7 * 24 * time.Hour},
		{in: "12h", want: 12 * time.Hour},
		{in: " 1D ", want: 24 * time.Hour},
		{in: "0d", bad: true},
		{in: "30m", bad: true},
		{in: "forever", bad: true},
		{in: "99999d", bad: true},
	}
	for _, tt := range tests {
		got, err := parseLifetime(tt.in)
		if (err != nil) != tt.bad || got != tt.want {
			t.Errorf("parseLifetime(%q) = %v, %v", tt.in, got, err)
		}
	}
}

// TestIngestEndToEnd enrolls a device, sends the Claude Code golden events
// gzipped, and sends them again: the second send must change nothing. Then
// an admin sees them in the reports.
func TestIngestEndToEnd(t *testing.T) {
	base, getenv := startServer(t, "TOKENKITTY_ADMIN_EMAIL", "admin@example.com", "TOKENKITTY_ADMIN_PASSWORD", "first admin password")
	out, status := adminRun(t, getenv, "create-enroll-code")
	code := regexp.MustCompile(`ENR(-[0-9A-Z]{5}){4}`).FindString(out)
	if status != 0 || code == "" {
		t.Fatalf("create-enroll-code: %d %s", status, out)
	}
	httpStatus, res := enroll(t, base, code, "ingest@example.com")
	if httpStatus != http.StatusCreated {
		t.Fatalf("enroll: %d %v", httpStatus, res)
	}

	golden, err := os.ReadFile("../fixtures/claude_code/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var events []json.RawMessage
	if err := json.Unmarshal(golden, &events); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"events": events})
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write(body)
	_ = zw.Close()

	send := func() map[string]any {
		req, _ := http.NewRequest(http.MethodPost, base+"/api/v1/ingest/events", bytes.NewReader(zipped.Bytes()))
		req.Header.Set("Authorization", "Bearer "+res["device_token"])
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Content-Encoding", "gzip")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ingest: %d %v", resp.StatusCode, out)
		}
		return out
	}
	n := float64(len(events))
	if got := send(); got["accepted"] != n || got["duplicates"] != 0.0 {
		t.Errorf("first send: %v, want %v accepted", got, n)
	}
	if got := send(); got["accepted"] != 0.0 || got["duplicates"] != n {
		t.Errorf("second send: %v, want %v duplicates", got, n)
	}

	// the admin sees the events once, through cost_daily_effective
	c, status := signIn(t, base, "admin@example.com", "first admin password")
	if status != http.StatusOK {
		t.Fatalf("sign-in: %d", status)
	}
	report := func(path string) map[string]any {
		t.Helper()
		resp, err := c.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %v", path, resp.StatusCode, out)
		}
		return out
	}
	sum := report("/api/v1/summary?from=2026-11-27&to=2026-11-27")
	tok, _ := sum["tokens"].(map[string]any)
	if tok["input"] != 37.0 || tok["output"] != 714.0 || sum["sessions"] != 2.0 || sum["active_people"] != 1.0 ||
		sum["cost_real_usd"] == "0.000000" || sum["cost_api_equivalent_usd"] != "0.000000" {
		t.Errorf("summary %v", sum)
	}
	repos, _ := report("/api/v1/breakdown?dimension=repo&from=2026-11-27&to=2026-11-27")["rows"].([]any)
	if len(repos) != 2 {
		t.Errorf("repo rows %v", repos)
	}
}
