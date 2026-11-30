package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveLoad(t *testing.T) {
	path := Path(t.TempDir())
	if _, err := Load(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load before enrolling: %v", err)
	}

	want := Config{Server: "https://tk.example.com", DeviceID: "dev-1", DeviceToken: "tk_dev_secret"}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || got != want {
		t.Fatalf("Load = %+v, %v", got, err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("config permissions = %o, want 600", perm)
		}
	}

	// overwriting works and leaves no temp files behind
	want.DeviceID = "dev-2"
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("config dir has %d entries, want 1", len(entries))
	}
}

func TestSaveRejectsIncomplete(t *testing.T) {
	if err := Save(Path(t.TempDir()), Config{Server: "https://x"}); err == nil {
		t.Error("saved an incomplete config")
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"bad.json": "{nope", "empty.json": "{}"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}
