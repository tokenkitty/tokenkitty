package api

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// isLoopbackHost reports whether a Host header names this machine: localhost,
// a name under .localhost, or a loopback address.
func isLoopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.Trim(strings.ToLower(host), "[]"), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// httpsOnly refuses plain HTTP from other machines (M5.2, D64). A request is
// served when it arrived over TLS, through a proxy that terminated TLS
// (X-Forwarded-Proto: https), or for a loopback host such as localhost
// (local use, and docker compose on the same machine). insecureDev
// (TOKENKITTY_INSECURE_DEV=1) turns the check off for test setups. Health
// checks are always served.
func httpsOnly(insecureDev bool, next http.Handler) http.Handler {
	if insecureDev {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isHTTPS(r) || isLoopbackHost(r.Host) || r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusForbidden, "https_required",
			"this server accepts HTTPS only: put it behind a reverse proxy with TLS, or set TOKENKITTY_INSECURE_DEV=1 for a test setup")
	})
}

// csp is the dashboard's Content-Security-Policy: its own scripts only (no
// inline scripts), inline style attributes for charts, nothing framed.
const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// rateLimiter allows `limit` requests per key in each window, counted in
// fixed windows. It forgets old keys as it goes, so its memory stays bounded.
type rateLimiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu    sync.Mutex
	count map[string]window
}

type window struct {
	start time.Time
	n     int
}

const rateMaxKeys = 50_000

func newRateLimiter(limit int, per time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: per, now: time.Now, count: map[string]window{}}
}

// allow counts a request for key and reports whether it is within the limit,
// and if not, how long until the window ends.
func (l *rateLimiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w, ok := l.count[key]
	if !ok || now.Sub(w.start) >= l.window {
		if len(l.count) >= rateMaxKeys {
			for k, old := range l.count {
				if now.Sub(old.start) >= l.window {
					delete(l.count, k)
				}
			}
		}
		w = window{start: now}
	}
	if w.n >= l.limit {
		return false, w.start.Add(l.window).Sub(now)
	}
	w.n++
	l.count[key] = w
	return true, 0
}

// limited answers 429 with Retry-After when key is over the limit.
func limited(l *rateLimiter, key func(*http.Request) string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := l.allow(key(r)); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests; try again later")
			return
		}
		next(w, r)
	}
}

// clientIP is the connection's address. X-Forwarded-For is not trusted: behind
// a proxy all clients share one key, which only makes the limit stricter.
func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
