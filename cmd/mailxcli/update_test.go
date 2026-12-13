package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// releaseServer serves a fake GitHub release: the latest-release JSON, a
// checksums file and one binary.
func releaseServer(t *testing.T, tag string, bin []byte, sum string) *httptest.Server {
	t.Helper()
	if sum == "" {
		h := sha256.Sum256(bin)
		sum = hex.EncodeToString(h[:])
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"tag_name":%q}`, tag)
	})
	mux.HandleFunc("/dl/"+tag+"/checksums.txt", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "%s  mailx_linux_amd64\n%s  mailx_windows_amd64.exe\n", sum, strings.Repeat("0", 64))
	})
	mux.HandleFunc("/dl/"+tag+"/mailx_linux_amd64", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bin)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func testUpdater(t *testing.T, srv *httptest.Server, current string) (updater, string, *bytes.Buffer) {
	t.Helper()
	target := filepath.Join(t.TempDir(), "mailx")
	if err := os.WriteFile(target, []byte("old build"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	return updater{
		client: srv.Client(), api: srv.URL + "/latest", download: srv.URL + "/dl",
		current: current, target: target, goos: "linux", goarch: "amd64", out: out,
	}, target, out
}

func TestUpdateReplacesBinary(t *testing.T) {
	srv := releaseServer(t, "v0.51.0", []byte("new build"), "")
	u, target, out := testUpdater(t, srv, "v0.50.0")
	if err := selfUpdate(context.Background(), u); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "new build" {
		t.Fatalf("target = %q, want the new build", got)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("new file is not executable: %v", fi.Mode())
	}
	if !strings.Contains(out.String(), "Updated to v0.51.0") {
		t.Fatalf("output = %q", out.String())
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".mailx-update-*"))
	if len(left) != 0 {
		t.Fatalf("temp files left behind: %v", left)
	}
}

func TestUpdateRefusesBadChecksum(t *testing.T) {
	srv := releaseServer(t, "v0.51.0", []byte("tampered build"), strings.Repeat("a", 64))
	u, target, _ := testUpdater(t, srv, "v0.50.0")
	err := selfUpdate(context.Background(), u)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v, want a checksum refusal", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "old build" {
		t.Fatalf("target changed to %q after a bad checksum", got)
	}
}

func TestUpdateAlreadyLatest(t *testing.T) {
	srv := releaseServer(t, "v0.50.0", []byte("same"), "")
	u, target, out := testUpdater(t, srv, "v0.50.0")
	if err := selfUpdate(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "old build" {
		t.Fatalf("target changed when already latest")
	}
	if !strings.Contains(out.String(), "latest version") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestUpdateRefusesDevBuild(t *testing.T) {
	srv := releaseServer(t, "v0.51.0", []byte("new"), "")
	u, _, _ := testUpdater(t, srv, "dev")
	if err := selfUpdate(context.Background(), u); err == nil || !strings.Contains(err.Error(), "development build") {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateRefusesOddTag(t *testing.T) {
	srv := releaseServer(t, "../../evil", []byte("x"), "")
	u, target, _ := testUpdater(t, srv, "v0.50.0")
	if err := selfUpdate(context.Background(), u); err == nil {
		t.Fatal("an unsafe tag was accepted")
	}
	if got, _ := os.ReadFile(target); string(got) != "old build" {
		t.Fatal("target changed")
	}
}

func TestUpdateNoBuildForPlatform(t *testing.T) {
	srv := releaseServer(t, "v0.51.0", []byte("x"), "")
	u, _, _ := testUpdater(t, srv, "v0.50.0")
	u.goos, u.goarch = "plan9", "386"
	if err := selfUpdate(context.Background(), u); err == nil || !strings.Contains(err.Error(), "no build") {
		t.Fatalf("err = %v", err)
	}
}

func TestChecksumFor(t *testing.T) {
	sum := strings.Repeat("b", 64)
	list := sum + "  mailx_linux_arm64\n" + strings.Repeat("c", 64) + " *mailx_darwin_arm64\n"
	if got := checksumFor(list, "mailx_linux_arm64"); got != sum {
		t.Fatalf("got %q", got)
	}
	if got := checksumFor(list, "mailx_darwin_arm64"); got != strings.Repeat("c", 64) {
		t.Fatalf("binary-mode line not matched: %q", got)
	}
	if got := checksumFor(list, "mailx_linux"); got != "" {
		t.Fatalf("prefix matched: %q", got)
	}
}
