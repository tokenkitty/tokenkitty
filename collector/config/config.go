// Package config stores the collector's enrollment: the server URL and the
// device token. The token is a secret, so the file is written for the current
// user only.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Config is what `tokenkitty enroll` saves.
type Config struct {
	Server      string `json:"server"`
	DeviceID    string `json:"device_id"`
	DeviceToken string `json:"device_token"`
}

// Path returns the config file location inside configDir (os.UserConfigDir()).
func Path(configDir string) string {
	return filepath.Join(configDir, "tokenkitty", "config.json")
}

// Load reads the config. It returns an error wrapping os.ErrNotExist if the
// machine is not enrolled yet.
func Load(path string) (Config, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- the collector's own config file
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("read %s: %w", path, err)
	}
	if c.Server == "" || c.DeviceToken == "" {
		return Config{}, fmt.Errorf("%s is incomplete; enroll again with --force", path)
	}
	return c, nil
}

// Save writes the config atomically, readable and writable only by the current user.
func Save(path string, c Config) error {
	if c.Server == "" || c.DeviceID == "" || c.DeviceToken == "" {
		return errors.New("config needs a server, device id and device token")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, os.ErrInvalid) {
		_ = tmp.Close()
		return fmt.Errorf("protect config: %w", err)
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	return nil
}
