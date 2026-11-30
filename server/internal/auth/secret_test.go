package auth

import (
	"regexp"
	"strings"
	"testing"
)

func TestEnrollCode(t *testing.T) {
	format := regexp.MustCompile(`^ENR(-[0-9A-HJKMNP-TV-Z]{5}){4}$`)
	seen := map[string]bool{}
	for range 1000 {
		c := NewEnrollCode()
		if !format.MatchString(c) {
			t.Fatalf("bad code format %q", c)
		}
		if seen[c] {
			t.Fatalf("duplicate code %q", c)
		}
		seen[c] = true
	}
}

func TestNormalizeEnrollCode(t *testing.T) {
	if got := NormalizeEnrollCode("  enr-7k2qd-m4xrt-9bwzc-h3n8p\n"); got != "ENR-7K2QD-M4XRT-9BWZC-H3N8P" {
		t.Errorf("got %q", got)
	}
}

func TestDeviceToken(t *testing.T) {
	format := regexp.MustCompile(`^tk_dev_[A-Za-z0-9_-]{43}$`)
	a, b := NewDeviceToken(), NewDeviceToken()
	if !format.MatchString(a) || a == b {
		t.Errorf("tokens %q %q", a, b)
	}
}

func TestHash(t *testing.T) {
	// SHA-256 of "abc", from FIPS 180-2
	if got := Hash("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("Hash(abc) = %s", got)
	}
	if strings.Contains(Hash("tk_dev_secret"), "secret") {
		t.Error("hash contains the secret")
	}
}
