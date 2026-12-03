package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// MinSecretKeyLen is the shortest TOKENKITTY_SECRET_KEY accepted.
const MinSecretKeyLen = 32

// boxVersion starts every sealed value, so the scheme can change later.
const boxVersion = 1

// ErrSealed means a sealed value is damaged, or was sealed with another key.
var ErrSealed = errors.New("auth: cannot open sealed value (wrong TOKENKITTY_SECRET_KEY or damaged data)")

// Box encrypts integration credentials at rest with AES-256-GCM, using a key
// derived from the server's secret key with HKDF-SHA256 (D49).
type Box struct {
	aead cipher.AEAD
}

// NewBox derives the encryption key from secret (TOKENKITTY_SECRET_KEY).
func NewBox(secret string) (*Box, error) {
	if len(secret) < MinSecretKeyLen {
		return nil, fmt.Errorf("auth: secret key must be at least %d characters", MinSecretKeyLen)
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "tokenkitty integration credentials v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plaintext. label binds the value to its use (for example the
// integration name), so a sealed value cannot be moved to another row.
func (b *Box) Seal(plaintext []byte, label string) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic("auth: crypto/rand failed: " + err.Error())
	}
	out := append([]byte{boxVersion}, nonce...)
	return b.aead.Seal(out, nonce, plaintext, []byte(label))
}

// Open decrypts a value made by Seal with the same label.
func (b *Box) Open(sealed []byte, label string) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < 1+n+b.aead.Overhead() || sealed[0] != boxVersion {
		return nil, ErrSealed
	}
	plain, err := b.aead.Open(nil, sealed[1:1+n], sealed[1+n:], []byte(label))
	if err != nil {
		return nil, ErrSealed
	}
	return plain, nil
}
