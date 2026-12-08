package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

// Dashboard roles.
const (
	RoleAdmin  = "admin"  // everything, including settings
	RoleViewer = "viewer" // every report, no settings
	RoleSelf   = "self"   // only their own person's data
)

// ValidRole reports whether r is a dashboard role.
func ValidRole(r string) bool { return r == RoleAdmin || r == RoleViewer || r == RoleSelf }

// ErrExists means a row with the same unique key is already stored.
var ErrExists = errors.New("already exists")

// User is a dashboard account.
type User struct {
	ID    string
	Email string
	Role  string
	// PersonID is the person this account belongs to: the one set on the user,
	// else the person with the same email (ignoring case), else "".
	PersonID     string
	PasswordHash string // only set by UserByEmail
}

// userColumns selects a User; the person is resolved by email when not set.
const userColumns = `u.id::text, u.email, u.role,
	coalesce(u.person_id::text, (SELECT p.id::text FROM people p
		WHERE p.org_id = $1 AND lower(p.primary_email) = lower(u.email) LIMIT 1), '')`

// CreateUser adds a dashboard account. The email must be lowercase.
func (s *Store) CreateUser(ctx context.Context, email, role, passwordHash string) (User, error) {
	if !ValidRole(role) {
		return User{}, fmt.Errorf("invalid role %q", role)
	}
	return createUser(ctx, s.db, s.orgID, email, role, passwordHash)
}

func createUser(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}, orgID, email, role, passwordHash string) (User, error) {
	userID := id.New()
	// no password hash: the account signs in only through the identity provider
	_, err := q.Exec(ctx, `INSERT INTO users (id, email, password_hash, role) VALUES ($1, $2, $3, $4)`,
		userID, email, nullable(passwordHash), role)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return User{}, ErrExists
	}
	if err != nil {
		return User{}, err
	}
	// created from the server's command line or its first start: no signed-in user
	if err := audit(ctx, q, "", "user.create", map[string]any{"user_id": userID, "email": email, "role": role}); err != nil {
		return User{}, err
	}
	var u User
	err = q.QueryRow(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = $2`, orgID, userID).
		Scan(&u.ID, &u.Email, &u.Role, &u.PersonID)
	return u, err
}

// BootstrapAdmin creates an admin account only if there are no accounts yet,
// so the first start of a fresh install has a way in. It reports whether it
// created one. Concurrent starts create at most one.
func (s *Store) BootstrapAdmin(ctx context.Context, email, passwordHash string) (bool, error) {
	created := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('tokenkitty:bootstrap-admin'))`); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		if _, err := createUser(ctx, tx, s.orgID, email, RoleAdmin, passwordHash); err != nil {
			return err
		}
		created = true
		return nil
	})
	return created, err
}

// UserByEmail returns an account and its password hash, or ErrNotFound.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	var hash *string
	err := s.db.QueryRow(ctx, `SELECT `+userColumns+`, u.password_hash FROM users u WHERE lower(u.email) = lower($2)`, s.orgID, email).
		Scan(&u.ID, &u.Email, &u.Role, &u.PersonID, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if hash != nil {
		u.PasswordHash = *hash
	}
	return u, err
}

// ErrOIDCLinked means the account with the email is already linked to another
// identity provider account.
var ErrOIDCLinked = errors.New("account is linked to another identity provider account")

// UserByOIDC returns the account an identity provider account signs in to
// (D66). subject identifies it (issuer and subject). The first sign-in links
// the account with the same email, and only when the provider verified that
// email; later sign-ins match the subject alone, so a changed email still
// signs in. ErrNotFound means there is no account to sign in to.
func (s *Store) UserByOIDC(ctx context.Context, subject, email string, emailVerified bool) (User, error) {
	var u User
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users u WHERE u.oidc_subject = $2`, s.orgID, subject).
			Scan(&u.ID, &u.Email, &u.Role, &u.PersonID)
		if err == nil || !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !emailVerified || email == "" {
			return ErrNotFound
		}
		var linked *string
		err = tx.QueryRow(ctx, `SELECT `+userColumns+`, u.oidc_subject FROM users u WHERE lower(u.email) = lower($2) FOR UPDATE`, s.orgID, email).
			Scan(&u.ID, &u.Email, &u.Role, &u.PersonID, &linked)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if linked != nil {
			return ErrOIDCLinked
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET oidc_subject = $2 WHERE id = $1`, u.ID, subject); err != nil {
			return err
		}
		return audit(ctx, tx, u.ID, "user.oidc_link", map[string]any{"user_id": u.ID})
	})
	if err != nil {
		return User{}, err
	}
	return u, nil
}

// ListUsers returns every account, by email.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.Query(ctx, `SELECT `+userColumns+` FROM users u ORDER BY u.email`, s.orgID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (User, error) {
		var u User
		err := r.Scan(&u.ID, &u.Email, &u.Role, &u.PersonID)
		return u, err
	})
}

// SetPassword replaces an account's password and signs it out everywhere.
func (s *Store) SetPassword(ctx context.Context, email, passwordHash string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var userID string
		err := tx.QueryRow(ctx, `UPDATE users SET password_hash = $2 WHERE lower(email) = lower($1) RETURNING id::text`,
			email, passwordHash).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM user_sessions WHERE user_id = $1`, userID); err != nil {
			return err
		}
		return audit(ctx, tx, "", "user.password_reset", map[string]any{"user_id": userID})
	})
}

// CreateSession stores a login session by the hash of its token, and removes
// expired sessions. It returns when the session expires.
func (s *Store) CreateSession(ctx context.Context, userID, tokenHash string, ttl time.Duration) (time.Time, error) {
	now := s.now()
	expires := now.Add(ttl).UTC()
	if _, err := s.db.Exec(ctx, `DELETE FROM user_sessions WHERE expires_at <= $1`, now); err != nil {
		return time.Time{}, err
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO user_sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
		tokenHash, userID, now, expires); err != nil {
		return time.Time{}, err
	}
	return expires, audit(ctx, s.db, userID, "auth.login", nil)
}

// LoginFailed records a failed sign-in in the audit log. The password is
// never recorded; the email is, so an admin can see attempts on an account.
func (s *Store) LoginFailed(ctx context.Context, email string) error {
	return audit(ctx, s.db, "", "auth.login_failed", map[string]any{"email": email})
}

// UserBySession returns the account of an unexpired session, or ErrNotFound.
func (s *Store) UserBySession(ctx context.Context, tokenHash string) (User, error) {
	var u User
	err := s.db.QueryRow(ctx, `SELECT `+userColumns+` FROM user_sessions us JOIN users u ON u.id = us.user_id
		WHERE us.token_hash = $2 AND us.expires_at > $3`, s.orgID, tokenHash, s.now()).
		Scan(&u.ID, &u.Email, &u.Role, &u.PersonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// DeleteSession ends a session. Ending one that does not exist is not an error.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM user_sessions WHERE token_hash = $1`, tokenHash)
	return err
}
