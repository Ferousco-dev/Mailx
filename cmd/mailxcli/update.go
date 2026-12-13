package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/buildinfo"
)

// Releases come from GitHub, built by .github/workflows/release.yml: one file
// per platform (mailx_<os>_<arch>[.exe]) plus checksums.txt.
const (
	releaseAPI      = "https://api.github.com/repos/Ferousco-dev/Mailx/releases/latest"
	releaseDownload = "https://github.com/Ferousco-dev/Mailx/releases/download"
	maxBinaryBytes  = 100 << 20
)

// updater holds everything selfUpdate touches, so tests can point it at a
// local server and a temporary file.
type updater struct {
	client   *http.Client
	api      string // latest-release JSON
	download string // base for <tag>/<file>
	current  string // running version, e.g. v0.50.0
	target   string // the mailx file to replace
	goos     string
	goarch   string
	out      io.Writer
}

func (a app) update(ctx context.Context, args []string) error {
	if len(args) == 1 && isHelp(args[0]) {
		fmt.Fprintln(a.stdout, "Usage: mailx update\n\nDownloads the latest release, checks it against its checksum and replaces this mailx.\nNothing changes if the download doesn't match.")
		return nil
	}
	if len(args) != 0 {
		return usageError("usage: mailx update")
	}
	exe, err := os.Executable()
	if err != nil {
		return errors.New("could not find where mailx is installed")
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return selfUpdate(ctx, updater{
		client:   &http.Client{Timeout: 2 * time.Minute},
		api:      releaseAPI,
		download: releaseDownload,
		current:  buildinfo.Get().Version,
		target:   exe,
		goos:     runtime.GOOS,
		goarch:   runtime.GOARCH,
		out:      a.stdout,
	})
}

func assetName(goos, goarch string) string {
	name := "mailx_" + goos + "_" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

func selfUpdate(ctx context.Context, u updater) error {
	if u.current == "dev" {
		return errors.New("this is a development build, so it can't update itself. Install a release with the install script")
	}
	latest, err := latestTag(ctx, u)
	if err != nil {
		return err
	}
	if latest == u.current {
		fmt.Fprintf(u.out, "You're on the latest version (%s).\n", u.current)
		return nil
	}

	file := assetName(u.goos, u.goarch)
	fmt.Fprintf(u.out, "Updating mailx %s to %s...\n", u.current, latest)
	sums, err := fetch(ctx, u, latest+"/checksums.txt", 1<<20)
	if err != nil {
		return err
	}
	want := checksumFor(string(sums), file)
	if want == "" {
		return fmt.Errorf("release %s has no build for %s/%s", latest, u.goos, u.goarch)
	}
	bin, err := fetch(ctx, u, latest+"/"+file, maxBinaryBytes)
	if err != nil {
		return err
	}
	got := sha256.Sum256(bin)
	if hex.EncodeToString(got[:]) != want {
		return errors.New("the download doesn't match its checksum, so mailx was not changed")
	}
	if err := replaceFile(u.target, bin, u.goos); err != nil {
		return err
	}
	fmt.Fprintf(u.out, "Updated to %s.\n", latest)
	return nil
}

func latestTag(ctx context.Context, u updater) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.api, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := u.client.Do(req)
	if err != nil {
		return "", errors.New("could not reach GitHub to check for updates")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("could not check for updates (GitHub said %d)", resp.StatusCode)
	}
	var rel struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil || !validTag(rel.Tag) {
		return "", errors.New("could not read the latest release")
	}
	return rel.Tag, nil
}

// validTag accepts tags like v1.2.3 or v1.2.3-rc.1 only, so a tag can never
// change the download path.
func validTag(t string) bool {
	if len(t) < 2 || len(t) > 64 || t[0] != 'v' {
		return false
	}
	for _, c := range t[1:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func fetch(ctx context.Context, u updater, path string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.download+"/"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, errors.New("download failed. Check your connection and try again")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed (%d)", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errors.New("download failed. Check your connection and try again")
	}
	if int64(len(b)) > limit {
		return nil, errors.New("the download is larger than expected, so it was not used")
	}
	return b, nil
}

// checksumFor finds the sha256 for file in a `sha256sum` style list.
func checksumFor(sums, file string) string {
	for _, line := range strings.Split(sums, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == file && len(f[0]) == 64 {
			return strings.ToLower(f[0])
		}
	}
	return ""
}

// replaceFile writes the new binary next to the old one, then swaps it in
// with a rename, so mailx is never left half written. Windows can't replace
// a running program, so the old one is moved aside first.
func replaceFile(target string, data []byte, goos string) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".mailx-update-*")
	if err != nil {
		return fmt.Errorf("can't write to %s. Run the install script again, or update with permission to that folder", dir)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return errors.New("could not write the update")
	}
	if err := tmp.Close(); err != nil {
		return errors.New("could not write the update")
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		return errors.New("could not write the update")
	}
	if goos == "windows" {
		old := target + ".old"
		_ = os.Remove(old)
		if err := os.Rename(target, old); err != nil {
			return errors.New("could not replace mailx. Close other mailx windows and try again")
		}
		if err := os.Rename(tmpName, target); err != nil {
			_ = os.Rename(old, target)
			return errors.New("could not replace mailx")
		}
		return nil
	}
	if err := os.Rename(tmpName, target); err != nil {
		return errors.New("could not replace mailx")
	}
	return nil
}
