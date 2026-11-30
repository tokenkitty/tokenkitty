package id

import (
	"regexp"
	"testing"
	"time"
)

var uuidV7 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewFormat(t *testing.T) {
	for range 1000 {
		if s := New(); !uuidV7.MatchString(s) {
			t.Fatalf("not a UUIDv7: %s", s)
		}
	}
}

func TestNewIsOrderedAndUnique(t *testing.T) {
	seen := map[string]bool{}
	prev := ""
	for range 10_000 {
		s := New()
		if seen[s] {
			t.Fatalf("duplicate id %s", s)
		}
		seen[s] = true
		if s <= prev {
			t.Fatalf("ids not increasing: %s after %s", s, prev)
		}
		prev = s
	}
}

func TestTimestamp(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	u := newV7(at)
	ms := int64(u[0])<<40 | int64(u[1])<<32 | int64(u[2])<<24 | int64(u[3])<<16 | int64(u[4])<<8 | int64(u[5])
	if ms < at.UnixMilli() {
		t.Errorf("timestamp %d is before %d", ms, at.UnixMilli())
	}
}
