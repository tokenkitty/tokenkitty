package server

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRunCommands(t *testing.T) {
	tests := []struct {
		args []string
		env  map[string]string
		code int
		err  string
	}{
		{args: []string{"version"}, code: 0},
		{args: []string{"help"}, code: 0},
		{args: []string{"frobnicate"}, code: 2, err: "unknown command"},
		{args: []string{"serve"}, code: 1, err: "DATABASE_URL is required"},
		{args: []string{"healthcheck"}, env: map[string]string{"TOKENKITTY_LISTEN_ADDR": "127.0.0.1:1"}, code: 1, err: "not ready"},
		{args: []string{"healthcheck"}, env: map[string]string{"TOKENKITTY_LISTEN_ADDR": "nope"}, code: 1, err: "bad TOKENKITTY_LISTEN_ADDR"},
	}
	for _, tt := range tests {
		var out, errOut bytes.Buffer
		getenv := func(k string) string { return tt.env[k] }
		if got := Run(context.Background(), tt.args, getenv, &out, &errOut); got != tt.code || !strings.Contains(errOut.String(), tt.err) {
			t.Errorf("Run(%v) = %d %q, want %d containing %q", tt.args, got, errOut.String(), tt.code, tt.err)
		}
	}
}

// TestServe starts the real server against a test database, checks it becomes
// ready, then stops it. It needs TOKENKITTY_TEST_DATABASE_URL (task test:db).
func TestServe(t *testing.T) {
	dbURL := os.Getenv("TOKENKITTY_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TOKENKITTY_TEST_DATABASE_URL not set")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	env := map[string]string{"DATABASE_URL": dbURL, "TOKENKITTY_LISTEN_ADDR": addr}
	getenv := func(k string) string { return env[k] }
	ctx, stop := context.WithCancel(context.Background())
	var logs bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- Run(ctx, []string{"serve"}, getenv, &logs, &logs) }()

	deadline := time.Now().Add(30 * time.Second)
	for Run(context.Background(), []string{"healthcheck"}, getenv, &bytes.Buffer{}, &bytes.Buffer{}) != 0 {
		if time.Now().After(deadline) {
			stop()
			t.Fatalf("server never became ready; logs:\n%s", logs.String())
		}
		time.Sleep(200 * time.Millisecond)
	}

	resp, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("healthz = %d", resp.StatusCode)
	}

	stop()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("serve exited %d; logs:\n%s", code, logs.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("server did not shut down")
	}
	if !strings.Contains(logs.String(), `"msg":"database ready"`) {
		t.Errorf("missing startup log; logs:\n%s", logs.String())
	}
}
