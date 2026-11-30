package repo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	tests := []struct {
		in   string
		want string // "" means not ok
	}{
		{"https://github.com/acme/api.git", "github.com/acme/api"},
		{"https://github.com/Acme/API", "github.com/acme/api"},
		{"https://user:ghp_secret@github.com/acme/api.git", "github.com/acme/api"},
		{"git@github.com:acme/api.git", "github.com/acme/api"},
		{"github.com:acme/api", "github.com/acme/api"},
		{"ssh://git@gitlab.example.com:2222/group/sub/api.git", "gitlab.example.com/group/sub/api"},
		{"https://gitlab.example.com:8443/group/api/", "gitlab.example.com/group/api"},
		{"https://dev.azure.com/org/project/_git/api", "dev.azure.com/org/project/_git/api"},
		{"git://localhost/acme/api.git", "localhost/acme/api"},
		{"file:///srv/git/api.git", ""},
		{"/srv/git/api.git", ""},
		{`C:\repos\api`, ""},
		{"../api", ""},
		{"https://github.com/acme", ""},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, ok := Normalize(tt.in)
			if (tt.want != "") != ok || got != tt.want {
				t.Errorf("Normalize(%q) = %q, %v; want %q", tt.in, got, ok, tt.want)
			}
			if strings.Contains(got, "secret") {
				t.Errorf("credentials leaked: %q", got)
			}
		})
	}
}

func TestLocalIDIsStableAndHidesPath(t *testing.T) {
	got := LocalID("/home/dev/secret-project")
	if got != LocalID("/home/dev/secret-project") {
		t.Fatal("LocalID is not deterministic")
	}
	if !strings.HasPrefix(got, "local/") || len(got) != len("local/")+12 || strings.Contains(got, "secret") {
		t.Errorf("LocalID = %q", got)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

const gitConfig = `[core]
	bare = false
[remote "upstream"]
	url = https://github.com/other/api.git
[remote "origin"]
	url = git@github.com:acme/api.git
	fetch = +refs/heads/*:refs/remotes/origin/*
`

func TestResolve(t *testing.T) {
	root := t.TempDir()

	// a normal repo, resolved from a subdirectory
	writeFile(t, filepath.Join(root, "api", ".git", "config"), gitConfig)
	sub := filepath.Join(root, "api", "cmd", "server")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	// a linked worktree: .git file -> gitdir with commondir -> main .git
	mainGit := filepath.Join(root, "api", ".git")
	wtGit := filepath.Join(mainGit, "worktrees", "feature")
	writeFile(t, filepath.Join(wtGit, "commondir"), "../..\n")
	writeFile(t, filepath.Join(root, "feature", ".git"), "gitdir: "+wtGit+"\n")

	// a repo with no origin
	writeFile(t, filepath.Join(root, "scratch", ".git", "config"), "[core]\n\tbare = false\n")

	// not a repo at all
	plain := filepath.Join(root, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}

	r := NewResolver()
	tests := []struct {
		name string
		dir  string
		want string
	}{
		{"subdirectory", sub, "github.com/acme/api"},
		{"worktree", filepath.Join(root, "feature"), "github.com/acme/api"},
		{"no origin", filepath.Join(root, "scratch"), LocalID(filepath.Join(root, "scratch"))},
		{"not a repo", plain, LocalID(plain)},
		{"missing dir", filepath.Join(root, "gone"), LocalID(filepath.Join(root, "gone"))},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := r.Resolve(tt.dir); got != tt.want {
				t.Errorf("Resolve(%q) = %q, want %q", tt.dir, got, tt.want)
			}
		})
	}
}
