package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pricing"
)

func userStore(t *testing.T) *Store {
	t.Helper()
	db, _ := testDB(t)
	org, _, err := EnsureOrg(context.Background(), db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	return New(db, org.ID, pricing.Default())
}

func TestBootstrapAdmin(t *testing.T) {
	s := userStore(t)
	ctx := context.Background()

	// concurrent first starts create exactly one admin
	var wg sync.WaitGroup
	results := make(chan bool, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			created, err := s.BootstrapAdmin(ctx, "admin@example.com", "hash")
			if err != nil {
				t.Error(err)
			}
			results <- created
		}()
	}
	wg.Wait()
	close(results)
	n := 0
	for c := range results {
		if c {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d starts created an admin, want 1", n)
	}

	// once any account exists, a different bootstrap email does nothing
	if created, err := s.BootstrapAdmin(ctx, "other@example.com", "hash"); err != nil || created {
		t.Errorf("second bootstrap: created=%v err=%v", created, err)
	}
	users, err := s.ListUsers(ctx)
	if err != nil || len(users) != 1 || users[0].Email != "admin@example.com" || users[0].Role != RoleAdmin {
		t.Errorf("users = %+v, err %v", users, err)
	}
}

func TestUsers(t *testing.T) {
	s := userStore(t)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, "dev@example.com", RoleSelf, "hash-1")
	if err != nil {
		t.Fatal(err)
	}
	if u.PersonID != "" {
		t.Errorf("person %q before any person exists", u.PersonID)
	}
	if _, err := s.CreateUser(ctx, "DEV@example.com", RoleViewer, "x"); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate email in other case: %v", err)
	}
	if _, err := s.CreateUser(ctx, "x@example.com", "root", "x"); err == nil {
		t.Error("invalid role accepted")
	}

	// enrolling a device later creates the person; the account finds it by email
	if _, err := s.CreateEnrollCode(ctx, "code", "", 0, time.Hour); err != nil {
		t.Fatal(err)
	}
	enr, err := s.Enroll(ctx, EnrollInput{CodeHash: "code", Email: "dev@example.com", TokenHash: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.UserByEmail(ctx, "Dev@Example.com")
	if err != nil || got.ID != u.ID || got.PersonID != enr.PersonID || got.PasswordHash != "hash-1" || got.Role != RoleSelf {
		t.Errorf("UserByEmail = %+v, %v (person %s)", got, err, enr.PersonID)
	}
	if _, err := s.UserByEmail(ctx, "nobody@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown email: %v", err)
	}
}

func TestSessions(t *testing.T) {
	s := userStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	u, err := s.CreateUser(ctx, "admin@example.com", RoleAdmin, "hash")
	if err != nil {
		t.Fatal(err)
	}
	exp, err := s.CreateSession(ctx, u.ID, "s1", 24*time.Hour)
	if err != nil || !exp.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("CreateSession: %v %v", exp, err)
	}
	if got, err := s.UserBySession(ctx, "s1"); err != nil || got.ID != u.ID || got.Role != RoleAdmin || got.PasswordHash != "" {
		t.Errorf("UserBySession = %+v, %v", got, err)
	}
	if _, err := s.UserBySession(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown session: %v", err)
	}

	// expired sessions stop working, and are removed when the next one is made
	now = now.Add(25 * time.Hour)
	if _, err := s.UserBySession(ctx, "s1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired session: %v", err)
	}
	if _, err := s.CreateSession(ctx, u.ID, "s2", time.Hour); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM user_sessions`).Scan(&n); err != nil || n != 1 {
		t.Errorf("sessions left = %d, %v", n, err)
	}

	// logout ends one session; a new password ends all of them
	if _, err := s.CreateSession(ctx, u.ID, "s3", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, "s2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserBySession(ctx, "s2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted session: %v", err)
	}
	if err := s.SetPassword(ctx, "ADMIN@example.com", "hash-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserBySession(ctx, "s3"); !errors.Is(err, ErrNotFound) {
		t.Errorf("session after password change: %v", err)
	}
	if got, _ := s.UserByEmail(ctx, "admin@example.com"); got.PasswordHash != "hash-2" {
		t.Errorf("password hash = %q", got.PasswordHash)
	}
	if err := s.SetPassword(ctx, "nobody@example.com", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetPassword unknown: %v", err)
	}
}
