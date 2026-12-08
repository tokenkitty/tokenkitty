package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeUsers struct {
	users    map[string]store.User // by email
	sessions map[string]string     // token hash -> email
	err      error
	failed   []string          // emails of failed sign-ins, as audited
	oidc     map[string]string // OIDC subject -> email
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{
		users: map[string]store.User{
			"admin@example.com": {ID: "u1", Email: "admin@example.com", Role: store.RoleAdmin, PasswordHash: auth.HashPassword("correct horse battery")},
			"dev@example.com":   {ID: "u2", Email: "dev@example.com", Role: store.RoleSelf, PersonID: "p2", PasswordHash: auth.HashPassword("another good pass")},
			"oidc@example.com":  {ID: "u3", Email: "oidc@example.com", Role: store.RoleViewer},
		},
		sessions: map[string]string{},
	}
}

func (f *fakeUsers) UserByEmail(_ context.Context, email string) (store.User, error) {
	if f.err != nil {
		return store.User{}, f.err
	}
	u, ok := f.users[email]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (f *fakeUsers) CreateSession(_ context.Context, userID, hash string, ttl time.Duration) (time.Time, error) {
	for email, u := range f.users {
		if u.ID == userID {
			f.sessions[hash] = email
		}
	}
	return time.Now().Add(ttl), nil
}

func (f *fakeUsers) UserBySession(_ context.Context, hash string) (store.User, error) {
	if f.err != nil {
		return store.User{}, f.err
	}
	email, ok := f.sessions[hash]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	u := f.users[email]
	u.PasswordHash = ""
	return u, nil
}

func (f *fakeUsers) DeleteSession(_ context.Context, hash string) error {
	delete(f.sessions, hash)
	return nil
}

func (f *fakeUsers) LoginFailed(_ context.Context, email string) error {
	f.failed = append(f.failed, email)
	return nil
}

// UserByOIDC links by verified email on first use, like the store.
func (f *fakeUsers) UserByOIDC(_ context.Context, subject, email string, verified bool) (store.User, error) {
	if f.oidc == nil {
		f.oidc = map[string]string{}
	}
	if e, ok := f.oidc[subject]; ok {
		return f.users[e], nil
	}
	u, ok := f.users[email]
	if !ok || !verified {
		return store.User{}, store.ErrNotFound
	}
	for _, e := range f.oidc {
		if e == email {
			return store.User{}, store.ErrOIDCLinked
		}
	}
	f.oidc[subject] = email
	return u, nil
}

func userHandler(f *fakeUsers) http.Handler {
	return NewHandler(Options{
		Logger: slog.New(slog.DiscardHandler),
		Ready:  func(context.Context) error { return nil },
		Users:  f,
	})
}

func login(h http.Handler, body string, mod ...func(*http.Request)) *httptest.ResponseRecorder {
	req := localRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	for _, m := range mod {
		m(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func sessionFrom(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	t.Fatalf("no session cookie; status %d: %s", rec.Code, rec.Body)
	return nil
}

func get(h http.Handler, path string, c *http.Cookie) *httptest.ResponseRecorder {
	req := localRequest(http.MethodGet, path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestLoginMeLogout(t *testing.T) {
	f := newFakeUsers()
	h := userHandler(f)

	rec := login(h, `{"email":" Admin@Example.com ","password":"correct horse battery"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	c := sessionFrom(t, rec)
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure || c.MaxAge <= 0 {
		t.Errorf("cookie %+v", c)
	}
	if !strings.HasPrefix(c.Value, auth.SessionTokenPrefix) {
		t.Errorf("cookie value %q", c.Value)
	}
	// only the hash of the token is stored
	if _, ok := f.sessions[auth.Hash(c.Value)]; !ok || len(f.sessions) != 1 {
		t.Errorf("sessions %v", f.sessions)
	}
	if strings.Contains(rec.Body.String(), "argon2") || strings.Contains(rec.Body.String(), c.Value) {
		t.Errorf("login body leaks a secret: %s", rec.Body)
	}

	rec = get(h, "/api/v1/me", c)
	var me struct {
		User userJSON `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("me: %d %s", rec.Code, rec.Body)
	}
	if me.User.ID != "u1" || me.User.Role != "admin" || me.User.PersonID != nil || me.User.Email != "admin@example.com" {
		t.Errorf("me = %+v", me.User)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}

	req := localRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.AddCookie(c)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || len(f.sessions) != 0 {
		t.Fatalf("logout: %d, sessions %v", rec.Code, f.sessions)
	}
	if cleared := sessionFrom(t, rec); cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Errorf("logout cookie %+v", cleared)
	}
	if rec := get(h, "/api/v1/me", c); rec.Code != http.StatusUnauthorized {
		t.Errorf("me after logout: %d", rec.Code)
	}
}

func TestLoginSelfUserHasPerson(t *testing.T) {
	h := userHandler(newFakeUsers())
	rec := login(h, `{"email":"dev@example.com","password":"another good pass"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"person_id":"p2"`) || !strings.Contains(rec.Body.String(), `"role":"self"`) {
		t.Errorf("login: %d %s", rec.Code, rec.Body)
	}
}

func TestLoginSecureCookie(t *testing.T) {
	h := userHandler(newFakeUsers())
	rec := login(h, `{"email":"admin@example.com","password":"correct horse battery"}`,
		func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") })
	if c := sessionFrom(t, rec); !c.Secure {
		t.Error("cookie not Secure behind an HTTPS proxy")
	}
}

func TestLoginRejected(t *testing.T) {
	cases := []struct {
		name, body string
		status     int
		code       string
	}{
		{"wrong password", `{"email":"admin@example.com","password":"wrong password!"}`, 401, "invalid_credentials"},
		{"unknown email", `{"email":"nobody@example.com","password":"correct horse battery"}`, 401, "invalid_credentials"},
		{"account without password", `{"email":"oidc@example.com","password":"anything at all"}`, 401, "invalid_credentials"},
		{"empty password", `{"email":"admin@example.com","password":""}`, 400, "invalid_field"},
		{"bad email", `{"email":"admin","password":"correct horse battery"}`, 400, "invalid_field"},
		{"unknown field", `{"email":"admin@example.com","password":"x","remember":true}`, 400, "invalid_field"},
		{"not json", `email=admin`, 400, "invalid_json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			users := newFakeUsers()
			rec := login(userHandler(users), tc.body)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
				t.Errorf("got %d %s, want %d %s", rec.Code, rec.Body, tc.status, tc.code)
			}
			// wrong credentials are audited, malformed requests are not
			if audited := len(users.failed) == 1; audited != (tc.status == 401) {
				t.Errorf("audited failures %v", users.failed)
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Error("cookie set on a failed login")
			}
		})
	}
}

func TestLoginRateLimit(t *testing.T) {
	h := userHandler(newFakeUsers())
	wrong := `{"email":"admin@example.com","password":"wrong password!"}`
	for i := range loginFailures {
		if rec := login(h, wrong); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	// now even the right password is refused for this email ...
	rec := login(h, `{"email":"admin@example.com","password":"correct horse battery"}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("after %d failures: %d, Retry-After %q", loginFailures, rec.Code, rec.Header().Get("Retry-After"))
	}
	// ... but not for another one
	if rec := login(h, `{"email":"dev@example.com","password":"another good pass"}`); rec.Code != http.StatusOK {
		t.Errorf("other email: %d", rec.Code)
	}
}

func TestLoginLimiterWindow(t *testing.T) {
	l := newLoginLimiter()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	for range loginFailures - 1 {
		l.fail("a")
	}
	if l.blocked("a") != 0 {
		t.Fatal("blocked before the limit")
	}
	l.fail("a")
	if l.blocked("a") != loginWindow {
		t.Fatalf("blocked = %v", l.blocked("a"))
	}
	now = now.Add(loginWindow)
	if l.blocked("a") != 0 {
		t.Error("still blocked after the window")
	}
	// a success clears the count
	for range loginFailures - 1 {
		l.fail("b")
	}
	l.reset("b")
	l.fail("b")
	if l.blocked("b") != 0 {
		t.Error("count not reset by a success")
	}
}

func TestRequireUser(t *testing.T) {
	f := newFakeUsers()
	f.sessions[auth.Hash("tk_ses_viewer")] = "oidc@example.com"
	o := Options{Logger: slog.New(slog.DiscardHandler), Users: f}
	ok := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"user": userFrom(r.Context()).ID})
	}
	adminOnly := requireUser(o, ok, store.RoleAdmin)

	cases := []struct {
		name   string
		cookie string
		h      http.HandlerFunc
		status int
	}{
		{"no cookie", "", requireUser(o, ok), 401},
		{"wrong prefix", "tk_dev_abc", requireUser(o, ok), 401},
		{"unknown session", "tk_ses_nope", requireUser(o, ok), 401},
		{"signed in", "tk_ses_viewer", requireUser(o, ok), 200},
		{"wrong role", "tk_ses_viewer", adminOnly, 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := localRequest(http.MethodGet, "/x", nil)
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tc.cookie})
			}
			rec := httptest.NewRecorder()
			tc.h(rec, req)
			if rec.Code != tc.status {
				t.Errorf("status %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
		})
	}

	f.err = errors.New("db down")
	req := localRequest(http.MethodGet, "/x", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "tk_ses_viewer"})
	rec := httptest.NewRecorder()
	requireUser(o, ok)(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("store error: %d", rec.Code)
	}
}

func TestCrossOriginRefused(t *testing.T) {
	h := userHandler(newFakeUsers())
	body := `{"email":"admin@example.com","password":"correct horse battery"}`
	cases := []struct {
		name   string
		set    func(*http.Request)
		status int
	}{
		{"cross-site browser", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{"other origin", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403},
		{"same origin", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-origin") }, 200},
		{"no browser headers", func(*http.Request) {}, 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := login(h, body, tc.set)
			if rec.Code != tc.status {
				t.Errorf("status %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
		})
	}
}
