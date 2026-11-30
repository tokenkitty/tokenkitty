// Package id generates UUIDv7 row IDs (RFC 9562): time-ordered, so new rows
// cluster at the end of indexes.
package id

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"sync"
	"time"
)

var (
	mu     sync.Mutex
	lastMs int64
	seq    uint16 // 12-bit counter keeps IDs ordered within one millisecond
)

// New returns a new UUIDv7 as a lowercase hyphenated string.
func New() string {
	return format(newV7(time.Now()))
}

func newV7(now time.Time) [16]byte {
	var u [16]byte
	if _, err := rand.Read(u[:]); err != nil {
		panic("id: crypto/rand failed: " + err.Error())
	}

	ms := now.UnixMilli()
	mu.Lock()
	if ms <= lastMs {
		ms = lastMs // clock went back or same millisecond: stay monotonic
		seq++
		if seq > 0x0fff {
			ms++
			seq = 0
		}
	} else {
		seq = binary.BigEndian.Uint16(u[6:8]) & 0x03ff // random start, room to count up
	}
	lastMs = ms
	s := seq
	mu.Unlock()

	// 48-bit big-endian millisecond timestamp, then version 7 and the 12-bit sequence
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(ms)) // #nosec G115 -- Unix milliseconds are positive
	copy(u[0:6], ts[2:8])
	binary.BigEndian.PutUint16(u[6:8], 0x7000|s&0x0fff)
	// RFC 9562 variant
	u[8] = u[8]&0x3f | 0x80
	return u
}

func format(u [16]byte) string {
	var b [36]byte
	hex.Encode(b[0:8], u[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], u[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], u[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], u[8:10])
	b[23] = '-'
	hex.Encode(b[24:], u[10:])
	return string(b[:])
}
