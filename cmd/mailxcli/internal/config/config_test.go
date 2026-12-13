package config

import (
	"os"
	"path/filepath"
	"testing"
)

func envMap(m map[string]string) Env { return func(k string) string { return m[k] } }

func TestSaveIsOwnerOnlyAndRoundTrips(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mailx", "config.json")
	env := envMap(map[string]string{"MAILX_CONFIG": p})
	if _, err := Save(env, Config{APIURL: "https://api.example.com", APIKey: "mx_secret_key_1234"}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("config file mode = %v, want 0600", fi.Mode().Perm())
	}
	di, _ := os.Stat(filepath.Dir(p))
	if di.Mode().Perm() != 0o700 {
		t.Errorf("config dir mode = %v, want 0700", di.Mode().Perm())
	}
	got, err := Load(env)
	if err != nil {
		t.Fatal(err)
	}
	if got.APIURL != "https://api.example.com" || got.APIKey != "mx_secret_key_1234" {
		t.Errorf("round trip = %+v", got)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".config-*"))
	if len(leftovers) != 0 {
		t.Errorf("temp files left behind: %v", leftovers)
	}
}

func TestEnvironmentOverridesAndDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	got, err := Load(envMap(map[string]string{"MAILX_CONFIG": p}))
	if err != nil {
		t.Fatal(err)
	}
	if got.APIURL != DefaultAPIURL || got.APIKey != "" {
		t.Errorf("missing file should give defaults, got %+v", got)
	}
	if _, err := Save(envMap(map[string]string{"MAILX_CONFIG": p}), Config{APIURL: "https://saved", APIKey: "saved"}); err != nil {
		t.Fatal(err)
	}
	got, _ = Load(envMap(map[string]string{"MAILX_CONFIG": p, "MAILX_API_KEY": "from-env", "MAILX_API_URL": "https://env/"}))
	if got.APIKey != "from-env" || got.APIURL != "https://env" {
		t.Errorf("env must win and trailing slash trimmed, got %+v", got)
	}
}

func TestMaskKeyNeverShowsTheWholeKey(t *testing.T) {
	for _, k := range []string{"short", "mx_live_abcdefghijklmnopqrstuvwxyz"} {
		m := MaskKey(k)
		if m == k {
			t.Errorf("MaskKey(%q) returned the key unchanged", k)
		}
	}
}
