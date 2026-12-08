package store

import (
	"context"
	"errors"
	"testing"
)

func TestUserByOIDC(t *testing.T) {
	s, _ := identityStore(t)
	ctx := context.Background()
	ana, err := s.CreateUser(ctx, "ana@example.com", RoleAdmin, "")
	if err != nil {
		t.Fatal(err)
	}
	if u, err := s.UserByEmail(ctx, "ana@example.com"); err != nil || u.PasswordHash != "" {
		t.Fatalf("an account without a password: hash %q, err %v", u.PasswordHash, err)
	}
	if _, err := s.CreateUser(ctx, "bo@example.com", RoleViewer, "hash"); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		subject  string
		email    string
		verified bool
		wantID   string
		wantErr  error
	}{
		{"unverified email does not link", "iss|ana", "ana@example.com", false, "", ErrNotFound},
		{"no account for the email", "iss|cy", "cy@example.com", true, "", ErrNotFound},
		{"verified email links", "iss|ana", "ANA@example.com", true, ana.ID, nil},
		{"subject signs in after the email changed", "iss|ana", "ana@new.example", false, ana.ID, nil},
		{"linked account refuses another subject", "iss|mallory", "ana@example.com", true, "", ErrOIDCLinked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := s.UserByOIDC(ctx, tt.subject, tt.email, tt.verified)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if u.ID != tt.wantID {
				t.Fatalf("user = %q, want %q", u.ID, tt.wantID)
			}
		})
	}

	entries, err := s.ListAudit(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	links := 0
	for _, e := range entries {
		if e.Action == "user.oidc_link" {
			links++
		}
	}
	if links != 1 {
		t.Fatalf("audited %d links, want 1", links)
	}
}
