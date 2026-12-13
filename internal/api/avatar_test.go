package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ferousco-dev/mailx/internal/api/emails"
	"github.com/Ferousco-dev/mailx/internal/api/limits"
	"github.com/Ferousco-dev/mailx/internal/humanauth"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 320; x++ {
			img.Set(x, y, color.RGBA{20, 120, 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (d dashAPI) upload(t *testing.T, token, contentType string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("PUT", "/v1/me/avatar", bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	d.mux.ServeHTTP(rec, req)
	return rec
}

func avatarURL(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var me struct {
		AvatarURL *string `json:"avatar_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.AvatarURL == nil {
		return ""
	}
	return *me.AvatarURL
}

func TestAvatarUploadServeReplaceRemove(t *testing.T) {
	d := newDashAPIWith(t, false)
	s, err := d.svc.SignUp(context.Background(), "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}

	rec := d.upload(t, s.AccessToken, "image/png", testPNG(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	first := avatarURL(t, rec)
	if !strings.HasPrefix(first, "/v1/avatars/") {
		t.Fatalf("avatar_url = %q", first)
	}

	// Served without sign-in, as our own JPEG, with headers that stop a
	// browser treating it as anything else.
	got := d.do(t, "GET", first, "", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("get: %d", got.Code)
	}
	for k, v := range map[string]string{"Content-Type": "image/jpeg", "X-Content-Type-Options": "nosniff"} {
		if got.Header().Get(k) != v {
			t.Errorf("%s = %q, want %q", k, got.Header().Get(k), v)
		}
	}
	if !strings.Contains(got.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("missing CSP: %q", got.Header().Get("Content-Security-Policy"))
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(got.Body.Bytes()))
	if err != nil || format != "jpeg" || cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("served image: %v %s %dx%d", err, format, cfg.Width, cfg.Height)
	}

	// A new upload gets a new address; the old one stops working.
	rec = d.upload(t, s.AccessToken, "image/png", testPNG(t))
	second := avatarURL(t, rec)
	if second == first || second == "" {
		t.Fatalf("second upload kept the same address %q", second)
	}
	if code := d.do(t, "GET", first, "", nil).Code; code != http.StatusNotFound {
		t.Fatalf("old picture after replace: want 404, got %d", code)
	}

	// Removing clears the field and the image.
	rec = d.do(t, "DELETE", "/v1/me/avatar", s.AccessToken, nil)
	if rec.Code != http.StatusOK || avatarURL(t, rec) != "" {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if code := d.do(t, "GET", second, "", nil).Code; code != http.StatusNotFound {
		t.Fatalf("picture after delete: want 404, got %d", code)
	}
}

// Setting a picture by link drops the uploaded one, so its address dies.
func TestAvatarLinkReplacesUpload(t *testing.T) {
	d := newDashAPIWith(t, false)
	s, err := d.svc.SignUp(context.Background(), "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	up := avatarURL(t, d.upload(t, s.AccessToken, "image/png", testPNG(t)))
	if rec := d.do(t, "PATCH", "/v1/me", s.AccessToken, map[string]any{"avatar_url": "https://avatars.example.com/a.png"}); rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
	if code := d.do(t, "GET", up, "", nil).Code; code != http.StatusNotFound {
		t.Fatalf("uploaded picture after link: want 404, got %d", code)
	}
}

func TestAvatarUploadRefusals(t *testing.T) {
	d := newDashAPIWith(t, false)
	s, err := d.svc.SignUp(context.Background(), "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, token, ct string
		body            []byte
		code            int
	}{
		{"no sign-in", "", "image/png", testPNG(t), http.StatusUnauthorized},
		{"svg type", s.AccessToken, "image/svg+xml", []byte("<svg onload=alert(1)/>"), http.StatusUnsupportedMediaType},
		{"html as png", s.AccessToken, "image/png", []byte("<html><script>alert(1)</script>"), http.StatusUnprocessableEntity},
		{"too big", s.AccessToken, "image/png", append(testPNG(t), make([]byte, 6<<20)...), http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		if rec := d.upload(t, c.token, c.ct, c.body); rec.Code != c.code {
			t.Errorf("%s: want %d, got %d %s", c.name, c.code, rec.Code, rec.Body)
		}
	}
	for _, p := range []string{"/v1/avatars/nothex", "/v1/avatars/" + strings.Repeat("a", 32)} {
		if code := d.do(t, "GET", p, "", nil).Code; code != http.StatusNotFound {
			t.Errorf("GET %s: want 404, got %d", p, code)
		}
	}
}

func TestAvatarUploadIsRateLimited(t *testing.T) {
	p := testPolicy()
	rig := newAbuseRig(t, p)
	svc, err := humanauth.NewService(rig.db, []byte("test-secret-at-least-32-bytes-long!!"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mux := newMux(emails.NewEmailHandler(rig.db, store), rig.auth, func() error { return nil }, routeServices{humanAuth: svc, abuse: &limits.AbuseControls{Limiter: rig.limit, Policy: p}})
	d := dashAPI{mux: mux, db: rig.db, svc: svc}
	s, err := svc.SignUp(context.Background(), "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	img := testPNG(t)
	limited := false
	for i := 0; i < 10; i++ {
		if rec := d.upload(t, s.AccessToken, "image/png", img); rec.Code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("ten quick uploads were never rate limited")
	}
}
