package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/sources"
)

func testDeps(stdout, stderr *bytes.Buffer) deps {
	root := filepath.Join("..", "..", "fixtures", "claude_code")
	return deps{
		env: sources.Env{
			Home: filepath.Join(root, "no-home"),
			Getenv: func(k string) string {
				if k == "CLAUDE_CONFIG_DIR" {
					return root
				}
				return ""
			},
		},
		now:       func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) },
		loc:       time.UTC,
		configDir: filepath.Join(root, "no-config"),
		hostname:  func() (string, error) { return "Dev-Laptop", nil },
		stdout:    stdout,
		stderr:    stderr,
	}
}

func TestLocal(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"local", "--since", "2026-11-01"}, testDeps(&out, &errOut))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	got := out.String()
	// fixture totals: 5 calls, 37 input, 714 output, 7,300 cache write, 35,000 cache read
	total := "TOTAL"
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "TOTAL") {
			total = strings.Join(strings.Fields(line), " ")
		}
	}
	if !strings.HasPrefix(total, "TOTAL 5 37 714 7,300 35,000 $") {
		t.Errorf("total line = %q\n%s", total, got)
	}
	if !strings.Contains(got, "prices: snapshot") || strings.Contains(got, "CANARY") {
		t.Errorf("unexpected output:\n%s", got)
	}
}

func TestLocalDefaultSinceExcludesOldUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	// fixtures are from 2026-11-27; with now = 2026-11-30, "2d" starts on the 29th
	if code := run(context.Background(), []string{"local", "--since", "2d"}, testDeps(&out, &errOut)); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "No usage found") {
		t.Errorf("got:\n%s", out.String())
	}
}

func TestRunErrors(t *testing.T) {
	tests := []struct {
		args []string
		code int
	}{
		{nil, 2},
		{[]string{"frobnicate"}, 2},
		{[]string{"local", "--since", "soon"}, 1},
		{[]string{"local", "--pricing", "does-not-exist.yaml"}, 1},
		{[]string{"local", "extra"}, 1},
		{[]string{"version"}, 0},
		{[]string{"help"}, 0},
	}
	for _, tt := range tests {
		var out, errOut bytes.Buffer
		if got := run(context.Background(), tt.args, testDeps(&out, &errOut)); got != tt.code {
			t.Errorf("run(%v) = %d, want %d (stderr %q)", tt.args, got, tt.code, errOut.String())
		}
	}
}

func TestParseSince(t *testing.T) {
	eat := time.FixedZone("EAT", 3*3600)
	now := time.Date(2026, 11, 30, 1, 30, 0, 0, eat)
	tests := []struct {
		in   string
		want time.Time
		bad  bool
	}{
		{in: "1d", want: time.Date(2026, 11, 30, 0, 0, 0, 0, eat)},
		{in: "7d", want: time.Date(2026, 11, 24, 0, 0, 0, 0, eat)},
		{in: "7D", want: time.Date(2026, 11, 24, 0, 0, 0, 0, eat)},
		{in: "24h", want: time.Date(2026, 11, 29, 1, 30, 0, 0, eat)},
		{in: "2026-11-01", want: time.Date(2026, 11, 1, 0, 0, 0, 0, eat)},
		{in: "0d", bad: true},
		{in: "-3d", bad: true},
		{in: "7w", bad: true},
		{in: "", bad: true},
		{in: "d", bad: true},
	}
	for _, tt := range tests {
		got, err := parseSince(tt.in, now, eat)
		if (err != nil) != tt.bad {
			t.Errorf("parseSince(%q) error = %v", tt.in, err)
			continue
		}
		if !tt.bad && !got.Equal(tt.want) {
			t.Errorf("parseSince(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}
