package auth

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestBox(t *testing.T) {
	key := strings.Repeat("k", MinSecretKeyLen)
	b, err := NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte(`{"api_key":"sk-ant-admin-123"}`)
	sealed := b.Seal(secret, "anthropic")
	if bytes.Contains(sealed, []byte("sk-ant")) {
		t.Fatal("sealed value contains the plaintext")
	}
	if bytes.Equal(sealed, b.Seal(secret, "anthropic")) {
		t.Error("two seals of one value are equal: nonce reused")
	}
	got, err := b.Open(sealed, "anthropic")
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("open: %q %v", got, err)
	}

	other, _ := NewBox(strings.Repeat("x", MinSecretKeyLen))
	damaged := append([]byte{}, sealed...)
	damaged[len(damaged)-1] ^= 1
	for name, open := range map[string]func() ([]byte, error){
		"other key":     func() ([]byte, error) { return other.Open(sealed, "anthropic") },
		"other label":   func() ([]byte, error) { return b.Open(sealed, "cursor") },
		"damaged":       func() ([]byte, error) { return b.Open(damaged, "anthropic") },
		"too short":     func() ([]byte, error) { return b.Open(sealed[:5], "anthropic") },
		"wrong version": func() ([]byte, error) { return b.Open(append([]byte{9}, sealed[1:]...), "anthropic") },
	} {
		if _, err := open(); !errors.Is(err, ErrSealed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := NewBox("short"); err == nil {
		t.Error("short key accepted")
	}
}
