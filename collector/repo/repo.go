// Package repo turns a working directory into a repo identifier such as
// "github.com/acme/api". Only that identifier ever leaves the machine,
// never the directory path.
package repo

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// LocalID returns the identifier for a directory with no usable git remote:
// "local/" plus the first 12 hex characters of the SHA-256 of the path as given.
func LocalID(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return "local/" + hex.EncodeToString(sum[:])[:12]
}

// Normalize turns a git remote URL into "host/owner/repo". It drops the user,
// password, port and ".git" suffix and lowercases the result. ok is false for
// local or unrecognized remotes.
func Normalize(remote string) (id string, ok bool) {
	remote = strings.TrimSpace(remote)
	var host, path string

	switch {
	case strings.Contains(remote, "://"):
		u, err := url.Parse(remote)
		if err != nil || u.Scheme == "file" || u.Hostname() == "" {
			return "", false
		}
		host, path = u.Hostname(), u.Path
	default:
		// scp-like syntax: [user@]host:owner/repo
		before, after, found := strings.Cut(remote, ":")
		if !found || strings.ContainsAny(before, `/\`) || before == "" {
			return "", false
		}
		if _, h, hasUser := strings.Cut(before, "@"); hasUser {
			before = h
		}
		host, path = before, after
	}

	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	id = strings.ToLower(host + "/" + path)
	if event.CheckRepo(id) != nil || strings.HasPrefix(id, "local/") {
		return "", false
	}
	return id, true
}

// Resolver finds the repo for directories and caches the answers.
type Resolver struct {
	mu    sync.Mutex
	cache map[string]string
}

// NewResolver returns an empty Resolver.
func NewResolver() *Resolver {
	return &Resolver{cache: map[string]string{}}
}

// Resolve returns the repo identifier for dir: the normalized "origin" remote of
// the git repository containing dir, or LocalID(dir) if there is none.
func (r *Resolver) Resolve(dir string) string {
	if dir == "" {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if id, ok := r.cache[dir]; ok {
		return id
	}
	id := LocalID(dir)
	if remote := originURL(dir); remote != "" {
		if n, ok := Normalize(remote); ok {
			id = n
		}
	}
	r.cache[dir] = id
	return id
}

// originURL walks up from dir to the nearest git repository and returns the
// URL of its "origin" remote, or "" if there is none.
func originURL(dir string) string {
	for d := filepath.Clean(dir); ; {
		if cfg := configPath(filepath.Join(d, ".git")); cfg != "" {
			return readOrigin(cfg)
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// configPath returns the git config file for a .git entry, which is either a
// directory or a file ("gitdir: ...") for worktrees and submodules.
func configPath(dotGit string) string {
	info, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	gitDir := dotGit
	if !info.IsDir() {
		b, err := os.ReadFile(dotGit) // #nosec G304 -- path is <dir>/.git
		if err != nil {
			return ""
		}
		target, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
		if !ok {
			return ""
		}
		gitDir = strings.TrimSpace(target)
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(filepath.Dir(dotGit), gitDir)
		}
	}
	// Linked worktrees keep the shared config in the common dir.
	if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil { // #nosec G304 G703 -- inside the repo's git dir
		common := strings.TrimSpace(string(b))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitDir, common)
		}
		gitDir = common
	}
	return filepath.Join(gitDir, "config")
}

// readOrigin returns the first url in the [remote "origin"] section of a git config file.
func readOrigin(configFile string) string {
	f, err := os.Open(configFile) // #nosec G304 -- git config inside a .git dir
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	inOrigin := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inOrigin = strings.EqualFold(strings.Join(strings.Fields(line), " "), `[remote "origin"]`)
			continue
		}
		if !inOrigin {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if ok && strings.EqualFold(strings.TrimSpace(key), "url") {
			return strings.TrimSpace(val)
		}
	}
	return ""
}
