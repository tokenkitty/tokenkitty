package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// OIDCOptions configure sign-in through an OpenID Connect identity provider (D66).
type OIDCOptions struct {
	Issuer       string // the provider's issuer URL; its discovery document is read on first use
	ClientID     string
	ClientSecret string // empty for a public client (PKCE only)
	Name         string // shown on the sign-in button, e.g. "Okta"
	// RedirectURL is TOKENKITTY_BASE_URL + "/api/v1/auth/oidc/callback"; it
	// must be registered with the provider.
	RedirectURL string
}

const (
	oidcCookie     = "tk_oidc"
	oidcCookiePath = "/api/v1/auth/oidc/"
	oidcFlowTTL    = 10 * time.Minute
)

// oidcLogin reads the provider's discovery document on first use, and again
// after a failure, so the server starts even when the provider is down.
type oidcLogin struct {
	opts   OIDCOptions
	client *http.Client

	mu       sync.Mutex
	provider *oidc.Provider
}

func newOIDCLogin(opts OIDCOptions) *oidcLogin {
	return &oidcLogin{opts: opts, client: &http.Client{Timeout: 10 * time.Second}}
}

func (l *oidcLogin) ctx(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, l.client)
}

func (l *oidcLogin) config(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.provider == nil {
		p, err := oidc.NewProvider(l.ctx(ctx), l.opts.Issuer)
		if err != nil {
			return nil, nil, fmt.Errorf("read the identity provider's discovery document: %w", err)
		}
		l.provider = p
	}
	return l.provider, &oauth2.Config{
		ClientID:     l.opts.ClientID,
		ClientSecret: l.opts.ClientSecret,
		Endpoint:     l.provider.Endpoint(),
		RedirectURL:  l.opts.RedirectURL,
		Scopes:       []string{oidc.ScopeOpenID, "email"},
	}, nil
}

func mountOIDC(mux *http.ServeMux, o Options) {
	l := newOIDCLogin(*o.OIDC)
	starts := newRateLimiter(30, time.Minute)
	mux.HandleFunc("GET /api/v1/auth/oidc/start", limited(starts, clientIP, oidcStartHandler(o, l)))
	mux.HandleFunc("GET /api/v1/auth/oidc/callback", limited(starts, clientIP, oidcCallbackHandler(o, l)))
}

// authMethodsHandler tells the sign-in page which ways to sign in exist. It
// needs no session.
func authMethodsHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		var sso any
		if o.OIDC != nil {
			sso = map[string]string{"name": o.OIDC.Name, "start": "/api/v1/auth/oidc/start"}
		}
		writeJSON(w, http.StatusOK, map[string]any{"password": true, "oidc": sso})
	}
}

// oidcStartHandler sends the browser to the identity provider. The state,
// nonce and PKCE verifier are random and kept in a short-lived HttpOnly cookie
// that only the callback receives.
func oidcStartHandler(o Options, l *oidcLogin) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, conf, err := l.config(r.Context())
		if err != nil {
			o.Logger.Error("oidc sign-in unavailable", "err", err)
			http.Redirect(w, r, "/login?sso=unavailable", http.StatusFound)
			return
		}
		state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
		http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure whenever the request came over HTTPS; see isHTTPS
			Name: oidcCookie, Value: state + "." + nonce + "." + verifier, Path: oidcCookiePath,
			MaxAge: int(oidcFlowTTL.Seconds()), HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, conf.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
	}
}

// oidcCallbackHandler finishes the sign-in: it checks the state, exchanges the
// code (with the PKCE verifier), verifies the ID token and its nonce, and
// signs in to the account the provider account is linked to. Every outcome
// redirects to the dashboard; failures go to the sign-in page with a reason.
func oidcCallbackHandler(o Options, l *oidcLogin) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fail := func(reason string, email string) {
			if email != "" {
				if err := o.Users.LoginFailed(r.Context(), email); err != nil {
					o.Logger.Error("audit failed sign-in", "err", err)
				}
			}
			o.Logger.Info("oidc sign-in failed", "reason", reason)
			http.Redirect(w, r, "/login?sso="+reason, http.StatusFound)
		}
		// the flow cookie is used once
		http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure whenever the request came over HTTPS; see isHTTPS
			Name: oidcCookie, Value: "", Path: oidcCookiePath, MaxAge: -1,
			HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
		})
		q := r.URL.Query()
		if q.Get("error") != "" {
			fail("denied", "")
			return
		}
		c, err := r.Cookie(oidcCookie)
		if err != nil {
			fail("expired", "")
			return
		}
		parts := strings.Split(c.Value, ".")
		if len(parts) != 3 || q.Get("state") == "" || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(q.Get("state"))) != 1 {
			fail("expired", "")
			return
		}
		nonce, verifier := parts[1], parts[2]

		provider, conf, err := l.config(r.Context())
		if err != nil {
			o.Logger.Error("oidc sign-in unavailable", "err", err)
			fail("unavailable", "")
			return
		}
		ctx := l.ctx(r.Context())
		tok, err := conf.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(verifier))
		if err != nil {
			o.Logger.Warn("oidc code exchange failed", "err", err)
			fail("failed", "")
			return
		}
		raw, _ := tok.Extra("id_token").(string)
		idToken, err := provider.Verifier(&oidc.Config{ClientID: conf.ClientID}).Verify(ctx, raw)
		if err != nil {
			o.Logger.Warn("oidc id token rejected", "err", err)
			fail("failed", "")
			return
		}
		if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
			o.Logger.Warn("oidc id token has the wrong nonce")
			fail("failed", "")
			return
		}
		var claims struct {
			Email         string `json:"email"`
			EmailVerified *bool  `json:"email_verified"`
		}
		if err := idToken.Claims(&claims); err != nil {
			fail("failed", "")
			return
		}
		email, _ := normalizeEmail(claims.Email)
		verified := claims.EmailVerified != nil && *claims.EmailVerified

		// issuer and subject together identify the provider account
		u, err := o.Users.UserByOIDC(r.Context(), idToken.Issuer+"|"+idToken.Subject, email, verified)
		switch {
		case errors.Is(err, store.ErrNotFound) && email != "" && !verified:
			fail("unverified", email)
			return
		case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrOIDCLinked):
			fail("no_account", email)
			return
		case err != nil:
			o.Logger.Error("oidc account lookup failed", "err", err)
			fail("failed", "")
			return
		}

		token := auth.NewSessionToken()
		expires, err := o.Users.CreateSession(r.Context(), u.ID, auth.Hash(token), sessionTTL)
		if err != nil {
			o.Logger.Error("create session failed", "err", err)
			fail("failed", "")
			return
		}
		http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure whenever the request came over HTTPS; see isHTTPS
			Name: sessionCookie, Value: token, Path: "/", Expires: expires, MaxAge: int(time.Until(expires).Seconds()),
			HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
		})
		o.Logger.Info("signed in", "user_id", u.ID, "method", "oidc")
		http.Redirect(w, r, "/", http.StatusFound)
	}
}
