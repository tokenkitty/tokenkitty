package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// UserStore is what dashboard login needs from storage.
type UserStore interface {
	UserByEmail(ctx context.Context, email string) (store.User, error)
	CreateSession(ctx context.Context, userID, tokenHash string, ttl time.Duration) (time.Time, error)
	UserBySession(ctx context.Context, tokenHash string) (store.User, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	// LoginFailed records a failed sign-in in the audit log.
	LoginFailed(ctx context.Context, email string) error
	// UserByOIDC returns the account an identity provider account signs in to (D66).
	UserByOIDC(ctx context.Context, subject, email string, emailVerified bool) (store.User, error)
}

const (
	sessionCookie  = "tk_session"
	sessionTTL     = 14 * 24 * time.Hour
	maxLoginBody   = 4 << 10
	loginFailures  = 10               // failed logins per email ...
	loginWindow    = 15 * time.Minute // ... within this window, then 429 until it ends
	loginMaxTracks = 10000            // emails tracked at once; old entries are pruned
)

type userJSON struct {
	ID       string  `json:"id"`
	Email    string  `json:"email"`
	Role     string  `json:"role"`
	PersonID *string `json:"person_id"`
}

func toUserJSON(u store.User) userJSON {
	out := userJSON{ID: u.ID, Email: u.Email, Role: u.Role}
	if u.PersonID != "" {
		out.PersonID = &u.PersonID
	}
	return out
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func loginHandler(o Options, limit *loginLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req loginRequest
		if !decodeStrict(w, r, maxLoginBody, &req) {
			return
		}
		email, ok := normalizeEmail(req.Email)
		if !ok || req.Password == "" {
			writeFieldError(w, "email", "and password are required")
			return
		}
		if wait := limit.blocked(email); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			writeError(w, http.StatusTooManyRequests, "rate_limited", "too many failed sign-ins; try again later")
			return
		}

		u, err := o.Users.UserByEmail(r.Context(), email)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			o.Logger.Error("login lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "sign-in failed")
			return
		}
		// an unknown email or an account without a password costs the same time as a wrong password
		valid := false
		if err == nil && u.PasswordHash != "" {
			valid = auth.VerifyPassword(req.Password, u.PasswordHash)
		} else {
			auth.VerifyNothing(req.Password)
		}
		if !valid {
			limit.fail(email)
			if err := o.Users.LoginFailed(r.Context(), email); err != nil {
				o.Logger.Error("audit failed sign-in", "err", err)
			}
			o.Logger.Info("sign-in failed")
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "email or password is wrong")
			return
		}
		limit.reset(email)

		token := auth.NewSessionToken()
		expires, err := o.Users.CreateSession(r.Context(), u.ID, auth.Hash(token), sessionTTL)
		if err != nil {
			o.Logger.Error("create session failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "sign-in failed")
			return
		}
		http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure whenever the request came over HTTPS; see isHTTPS
			Name: sessionCookie, Value: token, Path: "/", Expires: expires, MaxAge: int(time.Until(expires).Seconds()),
			HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
		})
		o.Logger.Info("signed in", "user_id", u.ID)
		writeJSON(w, http.StatusOK, map[string]any{"user": toUserJSON(u)})
	}
}

func logoutHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			if err := o.Users.DeleteSession(r.Context(), auth.Hash(c.Value)); err != nil {
				o.Logger.Error("delete session failed", "err", err)
				writeError(w, http.StatusInternalServerError, "internal", "sign-out failed")
				return
			}
		}
		http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure whenever the request came over HTTPS; see isHTTPS
			Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
		})
		w.WriteHeader(http.StatusNoContent)
	}
}

// meHandler returns the signed-in user and, when reports are served, the org's
// name and reporting time zone (the dashboard counts days in it).
func meHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{"user": toUserJSON(userFrom(r.Context()))}
		if o.Reports != nil {
			org, err := o.Reports.OrgInfo(r.Context())
			if err != nil {
				o.Logger.Error("load org failed", "err", err)
				writeError(w, http.StatusInternalServerError, "internal", "could not load the organization")
				return
			}
			out["org"] = map[string]string{"name": org.Name, "reporting_tz": org.ReportingTZ}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// isHTTPS reports whether the browser reached the server over HTTPS, directly
// or through a proxy. The session cookie is marked Secure only then, so a
// plain-HTTP install on localhost still works; HTTPS is enforced in M5.2.
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

type userKey struct{}

// requireUser authenticates a dashboard user by the session cookie. When roles
// are given, the user must have one of them.
func requireUser(o Options, next http.HandlerFunc, roles ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || !strings.HasPrefix(c.Value, auth.SessionTokenPrefix) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "not signed in")
			return
		}
		u, err := o.Users.UserBySession(r.Context(), auth.Hash(c.Value))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "not signed in")
			return
		}
		if err != nil {
			o.Logger.Error("session lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "authentication failed")
			return
		}
		if len(roles) > 0 && !slices.Contains(roles, u.Role) {
			writeError(w, http.StatusForbidden, "forbidden", "your role does not allow this")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	}
}

// userFrom returns the user authenticated by requireUser.
func userFrom(ctx context.Context) store.User {
	u, _ := ctx.Value(userKey{}).(store.User)
	return u
}

// loginLimiter counts failed sign-ins per email, in memory.
type loginLimiter struct {
	mu    sync.Mutex
	now   func() time.Time
	tries map[string]loginTries
}

type loginTries struct {
	start time.Time
	n     int
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{now: time.Now, tries: map[string]loginTries{}}
}

// blocked returns how long sign-ins for email are refused, or 0.
func (l *loginLimiter) blocked(email string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	t, ok := l.tries[email]
	if !ok || t.n < loginFailures {
		return 0
	}
	left := t.start.Add(loginWindow).Sub(l.now())
	if left <= 0 {
		delete(l.tries, email)
		return 0
	}
	return left
}

func (l *loginLimiter) fail(email string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.tries) >= loginMaxTracks {
		for k, t := range l.tries {
			if now.Sub(t.start) >= loginWindow {
				delete(l.tries, k)
			}
		}
	}
	t := l.tries[email]
	if t.n == 0 || now.Sub(t.start) >= loginWindow {
		t = loginTries{start: now}
	}
	t.n++
	// when every tracked email is recent, new ones are not tracked until some expire
	if _, tracked := l.tries[email]; tracked || len(l.tries) < loginMaxTracks {
		l.tries[email] = t
	}
}

func (l *loginLimiter) reset(email string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.tries, email)
}
