package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"regexp"
	"strings"
	"testing"
)

// signIn posts a login through a client that keeps cookies, as a browser does.
func signIn(t *testing.T, base, email, password string) (*http.Client, int) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	resp, err := c.Post(base+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return c, resp.StatusCode
}

func me(t *testing.T, c *http.Client, base string) (int, map[string]any) {
	t.Helper()
	resp, err := c.Get(base + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		User map[string]any `json:"user"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out.User
}

// TestLoginFlow: the first start creates the admin from the environment, the
// admin signs in and out, and the admin commands add users and reset passwords.
func TestLoginFlow(t *testing.T) {
	base, getenv := startServer(t, "TOKENKITTY_ADMIN_EMAIL", "Admin@Example.com", "TOKENKITTY_ADMIN_PASSWORD", "first admin password")

	if _, status := signIn(t, base, "admin@example.com", "wrong password!"); status != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", status)
	}
	c, status := signIn(t, base, "ADMIN@example.com", "first admin password")
	if status != http.StatusOK {
		t.Fatalf("admin sign-in: %d", status)
	}
	if status, u := me(t, c, base); status != http.StatusOK || u["email"] != "admin@example.com" || u["role"] != "admin" {
		t.Fatalf("me: %d %v", status, u)
	}

	// a viewer account from the command line
	out, code := adminRun(t, getenv, "create-user", "--email", "viewer@example.com", "--role", "viewer")
	pw := regexp.MustCompile(`Password: (\S+)`).FindStringSubmatch(out)
	if code != 0 || pw == nil {
		t.Fatalf("create-user: %d\n%s", code, out)
	}
	viewer, status := signIn(t, base, "viewer@example.com", pw[1])
	if status != http.StatusOK {
		t.Fatalf("viewer sign-in: %d", status)
	}
	if out, code := adminRun(t, getenv, "create-user", "--email", "Viewer@example.com"); code == 0 || !strings.Contains(out, "already exists") {
		t.Errorf("duplicate create-user: %d %s", code, out)
	}
	// an account for the identity provider has no password to sign in with
	if out, code := adminRun(t, getenv, "create-user", "--email", "sso@example.com", "--sso"); code != 0 || strings.Contains(out, "Password:") {
		t.Fatalf("create-user --sso: %d\n%s", code, out)
	}
	if _, status := signIn(t, base, "sso@example.com", ""); status == http.StatusOK {
		t.Error("an --sso account signed in without a password")
	}
	// a password read from standard input, as the public demo's viewer account uses: it works
	// for sign-in, and the command never prints it
	const demoPassword = "a demo password 2026"
	adminStdin = strings.NewReader(demoPassword + "\n")
	t.Cleanup(func() { adminStdin = os.Stdin })
	out, code = adminRun(t, getenv, "create-user", "--email", "demo@example.com", "--role", "viewer", "--password-stdin")
	if code != 0 || strings.Contains(out, demoPassword) || strings.Contains(out, "Password:") {
		t.Fatalf("create-user --password-stdin: %d\n%s", code, out)
	}
	if _, status := signIn(t, base, "demo@example.com", demoPassword); status != http.StatusOK {
		t.Errorf("sign-in with the password from stdin: %d", status)
	}
	for _, tt := range []struct {
		name, stdin, want string
		extra             []string
	}{
		{"too short", "short\n", "at least", nil},
		{"nothing given", "", "needs a password", nil},
		{"only a line ending", "\n", "needs a password", nil},
		{"together with --sso", demoPassword + "\n", "without --password-stdin", []string{"--sso"}},
	} {
		adminStdin = strings.NewReader(tt.stdin)
		args := append([]string{"create-user", "--email", "other@example.com", "--password-stdin"}, tt.extra...)
		if out, code := adminRun(t, getenv, args...); code == 0 || !strings.Contains(out, tt.want) {
			t.Errorf("%s: code %d, output %q, want an error containing %q", tt.name, code, out, tt.want)
		}
	}
	if out, code := adminRun(t, getenv, "list-users"); code != 0 || !strings.Contains(out, "admin@example.com") || !strings.Contains(out, "viewer@example.com") {
		t.Errorf("list-users: %d\n%s", code, out)
	}

	// a reset signs the viewer out and the old password stops working
	out, code = adminRun(t, getenv, "reset-password", "--email", "viewer@example.com")
	newPW := regexp.MustCompile(`: (\S+)\n`).FindStringSubmatch(out)
	if code != 0 || newPW == nil {
		t.Fatalf("reset-password: %d\n%s", code, out)
	}
	if status, _ := me(t, viewer, base); status != http.StatusUnauthorized {
		t.Errorf("viewer session after reset: %d", status)
	}
	if _, status := signIn(t, base, "viewer@example.com", pw[1]); status != http.StatusUnauthorized {
		t.Errorf("old password after reset: %d", status)
	}
	if _, status := signIn(t, base, "viewer@example.com", newPW[1]); status != http.StatusOK {
		t.Errorf("new password: %d", status)
	}

	// sign out
	resp, err := c.Post(base+"/api/v1/auth/logout", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("logout: %d", resp.StatusCode)
	}
	if status, _ := me(t, c, base); status != http.StatusUnauthorized {
		t.Errorf("me after logout: %d", status)
	}
}
