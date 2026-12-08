package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// fakeIdP is a minimal OpenID provider: discovery, keys and a token endpoint
// that checks the code and the PKCE verifier and returns a signed ID token.
type fakeIdP struct {
	srv       *httptest.Server
	key       *rsa.PrivateKey
	challenge string         // the code_challenge the browser brought
	claims    map[string]any // claims of the next ID token
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeIdP{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                p.srv.URL,
			"authorization_endpoint":                p.srv.URL + "/authorize",
			"token_endpoint":                        p.srv.URL + "/token",
			"jwks_uri":                              p.srv.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if r.FormValue("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": p.sign(t)})
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

func (p *fakeIdP) sign(t *testing.T) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(p.claims)
	obj, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	s, err := obj.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOIDCSignIn(t *testing.T) {
	tests := []struct {
		name     string
		claims   func(c map[string]any) // changes the default claims
		callback func(q url.Values)     // changes the callback query
		noCookie bool
		want     string // redirect target
	}{
		{name: "signs in", want: "/"},
		{name: "email case is ignored", claims: func(c map[string]any) { c["email"] = "OIDC@Example.com" }, want: "/"},
		{name: "provider refused", callback: func(q url.Values) { q.Set("error", "access_denied") }, want: "/login?sso=denied"},
		{name: "state does not match", callback: func(q url.Values) { q.Set("state", "other") }, want: "/login?sso=expired"},
		{name: "no flow cookie", noCookie: true, want: "/login?sso=expired"},
		{name: "bad code", callback: func(q url.Values) { q.Set("code", "bad") }, want: "/login?sso=failed"},
		{name: "wrong nonce", claims: func(c map[string]any) { c["nonce"] = "replayed" }, want: "/login?sso=failed"},
		{name: "token for another client", claims: func(c map[string]any) { c["aud"] = "someone-else" }, want: "/login?sso=failed"},
		{name: "expired token", claims: func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }, want: "/login?sso=failed"},
		{name: "email not verified", claims: func(c map[string]any) { c["email_verified"] = false }, want: "/login?sso=unverified"},
		{name: "email_verified missing", claims: func(c map[string]any) { delete(c, "email_verified") }, want: "/login?sso=unverified"},
		{name: "no account", claims: func(c map[string]any) { c["email"] = "stranger@example.com" }, want: "/login?sso=no_account"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idp := newFakeIdP(t)
			users := newFakeUsers()
			h := NewHandler(Options{
				Logger: slog.New(slog.DiscardHandler),
				Ready:  func(context.Context) error { return nil },
				Users:  users,
				OIDC: &OIDCOptions{Issuer: idp.srv.URL, ClientID: "tokenkitty", ClientSecret: "secret", Name: "Okta",
					RedirectURL: "https://tk.example/api/v1/auth/oidc/callback"},
			})

			// start: the browser is sent to the provider with state, nonce and a PKCE challenge
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, localRequest(http.MethodGet, "/api/v1/auth/oidc/start", nil))
			if rec.Code != http.StatusFound {
				t.Fatalf("start: status %d: %s", rec.Code, rec.Body)
			}
			to, err := url.Parse(rec.Header().Get("Location"))
			if err != nil || !strings.HasPrefix(to.String(), idp.srv.URL+"/authorize?") {
				t.Fatalf("start redirects to %q", rec.Header().Get("Location"))
			}
			aq := to.Query()
			if aq.Get("client_id") != "tokenkitty" || aq.Get("redirect_uri") != "https://tk.example/api/v1/auth/oidc/callback" ||
				aq.Get("code_challenge_method") != "S256" || !strings.Contains(aq.Get("scope"), "openid") ||
				aq.Get("state") == "" || aq.Get("nonce") == "" {
				t.Fatalf("authorize query %v", aq)
			}
			var flow *http.Cookie
			for _, c := range rec.Result().Cookies() {
				if c.Name == oidcCookie {
					flow = c
				}
			}
			if flow == nil || !flow.HttpOnly || flow.Path != oidcCookiePath {
				t.Fatalf("flow cookie %+v", flow)
			}
			idp.challenge = aq.Get("code_challenge")
			idp.claims = map[string]any{
				"iss": idp.srv.URL, "sub": "okta-123", "aud": "tokenkitty", "nonce": aq.Get("nonce"),
				"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
				"email": "oidc@example.com", "email_verified": true,
			}
			if tt.claims != nil {
				tt.claims(idp.claims)
			}

			// callback: the provider sends the browser back with a code
			cq := url.Values{"code": {"good-code"}, "state": {aq.Get("state")}}
			if tt.callback != nil {
				tt.callback(cq)
			}
			req := localRequest(http.MethodGet, "/api/v1/auth/oidc/callback?"+cq.Encode(), nil)
			if !tt.noCookie {
				req.AddCookie(flow)
			}
			rec = httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != tt.want {
				t.Fatalf("callback: status %d, location %q, want %q", rec.Code, rec.Header().Get("Location"), tt.want)
			}
			var session, cleared bool
			for _, c := range rec.Result().Cookies() {
				switch {
				case c.Name == sessionCookie && c.Value != "":
					session = true
				case c.Name == oidcCookie && c.MaxAge < 0:
					cleared = true
				}
			}
			if session != (tt.want == "/") {
				t.Fatalf("session cookie set: %v", session)
			}
			if !cleared {
				t.Fatal("the flow cookie was not cleared")
			}
		})
	}
}

func TestOIDCLinkedAccountRefusesOtherSubject(t *testing.T) {
	users := newFakeUsers()
	ctx := context.Background()
	if _, err := users.UserByOIDC(ctx, "iss|first", "oidc@example.com", true); err != nil {
		t.Fatal(err)
	}
	if _, err := users.UserByOIDC(ctx, "iss|second", "oidc@example.com", true); err == nil {
		t.Fatal("a second provider account signed in to a linked account")
	}
}

func TestAuthMethods(t *testing.T) {
	for _, tt := range []struct {
		name string
		oidc *OIDCOptions
		want string
	}{
		{"password only", nil, `{"oidc":null,"password":true}`},
		{"with oidc", &OIDCOptions{Issuer: "https://idp.example", ClientID: "c", Name: "Okta"},
			`{"oidc":{"name":"Okta","start":"/api/v1/auth/oidc/start"},"password":true}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil },
				Users: newFakeUsers(), OIDC: tt.oidc})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, localRequest(http.MethodGet, "/api/v1/auth/methods", nil))
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tt.want {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
		})
	}
}
