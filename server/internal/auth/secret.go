// Package auth creates and checks the server's secrets: enrollment codes,
// device tokens, dashboard session tokens and passwords. Tokens are stored only
// as SHA-256 hashes, passwords only as argon2id hashes.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// codeAlphabet is Crockford's base32: no I, L, O or U, so codes are easy to read aloud and type.
const codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// DeviceTokenPrefix starts every device token, so a leaked token is easy to recognize.
const DeviceTokenPrefix = "tk_dev_"

// NewEnrollCode returns a random enrollment code with 100 bits of entropy,
// such as ENR-7K2QD-M4XRT-9BWZC-H3N8P.
func NewEnrollCode() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic("auth: crypto/rand failed: " + err.Error())
	}
	var s strings.Builder
	s.WriteString("ENR")
	for i, v := range b {
		if i%5 == 0 {
			s.WriteByte('-')
		}
		s.WriteByte(codeAlphabet[v&31]) // 5 random bits per character
	}
	return s.String()
}

// NormalizeEnrollCode makes a code as typed comparable: surrounding spaces
// removed and letters uppercased.
func NormalizeEnrollCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// NewDeviceToken returns a random device token with 256 bits of entropy.
func NewDeviceToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("auth: crypto/rand failed: " + err.Error())
	}
	return DeviceTokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// Hash returns the hex SHA-256 of a secret, the only form the server stores.
// The secrets are random and long, so a plain hash is safe; no salt is needed.
func Hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
