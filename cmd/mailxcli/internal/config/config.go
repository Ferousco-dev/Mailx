// Package config stores the developer CLI's settings: the API address and
// the API key saved by `mailx login`.
//
// The file lives in the user's config directory (for example
// ~/Library/Application Support/mailx/config.json on macOS or
// ~/.config/mailx/config.json on Linux), in a folder only the user can
// open (0700), and the file itself is readable only by the user (0600).
// MAILX_API_KEY and MAILX_API_URL override what is saved, so CI jobs can
// use the CLI without writing a key to disk.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DefaultAPIURL is the server mailx talks to when nothing else is set.
// Release builds set it to the hosted MailX with
// -ldflags "-X .../config.DefaultAPIURL=https://..." (see release.yml);
// a local build points at the local stack (MAILX_HTTP_ADDR defaults to :8080).
var DefaultAPIURL = "http://localhost:8080"

// Config is what `mailx login` saves.
type Config struct {
	APIURL string `json:"api_url"`
	APIKey string `json:"api_key"`
}

// Env lets tests replace the process environment.
type Env func(string) string

// Path returns the config file location. MAILX_CONFIG overrides it.
func Path(env Env) (string, error) {
	if p := env("MAILX_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find config folder: %w", err)
	}
	return filepath.Join(dir, "mailx", "config.json"), nil
}

// Load reads the saved config (a missing file is not an error) and
// applies the environment overrides.
func Load(env Env) (Config, error) {
	var c Config
	p, err := Path(env)
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return c, fmt.Errorf("read %s: %w", p, err)
	default:
		if err := json.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("read %s: not valid JSON: %w", p, err)
		}
	}
	if v := env("MAILX_API_URL"); v != "" {
		c.APIURL = v
	}
	if v := env("MAILX_API_KEY"); v != "" {
		c.APIKey = v
	}
	if c.APIURL == "" {
		c.APIURL = DefaultAPIURL
	}
	c.APIURL = strings.TrimRight(c.APIURL, "/")
	return c, nil
}

// Save writes the config with owner-only permissions. It writes a temp
// file and renames it, so a crash never leaves half a key on disk.
func Save(env Env, c Config) (string, error) {
	p, err := Path(env)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return "", fmt.Errorf("write config: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", fmt.Errorf("write config: %w", err)
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return "", fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("write config: %w", err)
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return "", fmt.Errorf("write config: %w", err)
	}
	return p, nil
}

// Remove deletes the saved config (used by `mailx logout`).
func Remove(env Env) (string, error) {
	p, err := Path(env)
	if err != nil {
		return "", err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("remove %s: %w", p, err)
	}
	return p, nil
}

// MaskKey shows enough of a key to recognise it, never the whole secret.
func MaskKey(k string) string {
	if len(k) <= 12 {
		return strings.Repeat("*", len(k))
	}
	return k[:8] + "..." + k[len(k)-4:]
}
