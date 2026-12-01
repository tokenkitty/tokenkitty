package auth

import (
	"strings"
	"testing"
)

func TestPassword(t *testing.T) {
	h := HashPassword("correct horse battery")
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("hash format: %s", h)
	}
	if h == HashPassword("correct horse battery") {
		t.Error("two hashes of one password are equal: salt missing")
	}
	if !VerifyPassword("correct horse battery", h) {
		t.Error("right password rejected")
	}
	for _, pw := range []string{"", "correct horse batter", "Correct horse battery", "correct horse battery "} {
		if VerifyPassword(pw, h) {
			t.Errorf("wrong password %q accepted", pw)
		}
	}
}

func TestVerifyMalformed(t *testing.T) {
	good := HashPassword("correct horse battery")
	parts := strings.Split(good, "$")
	for name, h := range map[string]string{
		"empty":         "",
		"bcrypt":        "$2a$10$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyzabcde",
		"argon2i":       strings.Replace(good, "argon2id", "argon2i", 1),
		"version":       strings.Replace(good, "v=19", "v=16", 1),
		"huge memory":   strings.Replace(good, "m=19456", "m=99999999", 1),
		"many passes":   strings.Replace(good, "t=2", "t=500", 1),
		"no threads":    strings.Replace(good, "p=1", "p=0", 1),
		"bad salt":      strings.Join([]string{"", parts[1], parts[2], parts[3], "!!", parts[5]}, "$"),
		"short key":     strings.Join([]string{"", parts[1], parts[2], parts[3], parts[4], "AAAA"}, "$"),
		"missing field": strings.Join(parts[:5], "$"),
	} {
		if VerifyPassword("correct horse battery", h) {
			t.Errorf("%s: accepted", name)
		}
	}
	if VerifyPassword(strings.Repeat("a", MaxPasswordLen+1), good) {
		t.Error("over-long password accepted")
	}
	if VerifyNothing("correct horse battery") {
		t.Error("VerifyNothing returned true")
	}
}

func TestPasswordPolicy(t *testing.T) {
	for pw, ok := range map[string]bool{
		"short":                               false,
		strings.Repeat("a", MinPasswordLen):   true,
		strings.Repeat("a", MaxPasswordLen):   true,
		strings.Repeat("a", MaxPasswordLen+1): false,
	} {
		if err := CheckPasswordPolicy(pw); (err == nil) != ok {
			t.Errorf("len %d: err %v, want ok=%v", len(pw), err, ok)
		}
	}
}

func TestGeneratedSecrets(t *testing.T) {
	pw := NewPassword()
	if len(pw) != 23 || CheckPasswordPolicy(pw) != nil || pw == NewPassword() {
		t.Errorf("NewPassword = %q", pw)
	}
	tok := NewSessionToken()
	if !strings.HasPrefix(tok, SessionTokenPrefix) || len(tok) != len(SessionTokenPrefix)+43 || tok == NewSessionToken() {
		t.Errorf("NewSessionToken = %q", tok)
	}
}
