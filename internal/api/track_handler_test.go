package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/Ferousco-dev/mailx/internal/api/emails"

	"github.com/Ferousco-dev/mailx/internal/api/tracker"

	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

func setupTrackingMux(t *testing.T) (http.Handler, *database.DB, string) {
	t.Helper()
	db := newTestDB(t)
	tenant := newTestTenant(t, db)
	verifyTestDomain(t, db, tenant.ID, "example.com")
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := emails.NewEmailHandler(db, store)
	h.TrackingSecret = []byte("s3cret")
	h.TrackingBaseURL = "https://track.example.com"
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(context.Background(), tenant.ID, "k", []string{string(auth.ScopeEmailsSend)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	track := &tracker.TrackHandler{DB: db, Secret: h.TrackingSecret}
	mux := newMux(h, authSvc, func() error { return nil }, routeServices{track: track})
	return authInjector{next: mux, token: gen.Raw}, db, tenant.ID
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func insertRealMessage(t *testing.T, db *database.DB, tenantID string) string {
	t.Helper()
	id, err := storage.NewID()
	if err != nil {
		t.Fatal(err)
	}
	msg, err := db.InsertMessage(context.Background(), database.NewMessage{
		ID: id, TenantID: tenantID, MailFrom: "<a@example.com>", MessageIDHeader: "<x@example.com>",
		Recipients: []database.RecipientInput{{Address: "<bob@example.com>"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return msg.ID
}

func TestTrackClickRedirectsAndRecordsEvent(t *testing.T) {
	mux, db, tenantID := setupTrackingMux(t)
	msgID := insertRealMessage(t, db, tenantID)
	h := &emails.EmailHandler{TrackingSecret: []byte("s3cret"), TrackingBaseURL: "https://track.example.com"}
	html, err := h.InjectTracking(tenantID, msgID, "bob@example.com", `<a href="https://example.com/page">go</a>`, false, true)
	if err != nil {
		t.Fatal(err)
	}
	start := indexOf(html, "/track/click/")
	token := html[start+len("/track/click/"):]
	token = token[:indexOf(token, `"`)]

	rec := doRaw(t, mux, "GET", "/track/click/"+token, "", nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "https://example.com/page" {
		t.Fatalf("unexpected redirect: %q", loc)
	}
	events, err := db.ListMessageEvents(context.Background(), msgID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.Type == database.EventClicked {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a clicked event, got %+v", events)
	}
}

func TestTrackOpenRecordsEventAndServesPixel(t *testing.T) {
	mux, db, tenantID := setupTrackingMux(t)
	msgID := insertRealMessage(t, db, tenantID)
	h := &emails.EmailHandler{TrackingSecret: []byte("s3cret"), TrackingBaseURL: "https://track.example.com"}
	html, err := h.InjectTracking(tenantID, msgID, "bob@example.com", "<html><body>hi</body></html>", true, false)
	if err != nil {
		t.Fatal(err)
	}
	start := indexOf(html, "/track/open/")
	token := html[start+len("/track/open/"):]
	token = token[:indexOf(token, `"`)]

	rec := doRaw(t, mux, "GET", "/track/open/"+token, "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/gif" {
		t.Fatalf("got %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	events, err := db.ListMessageEvents(context.Background(), msgID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.Type == database.EventOpened {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected an opened event, got %+v", events)
	}
}

func TestTrackClickInvalidTokenNotFound(t *testing.T) {
	mux, _, _ := setupTrackingMux(t)
	rec := doRaw(t, mux, "GET", "/track/click/bogus", "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("got %d", rec.Code)
	}
}

// TestTrackHardeningH3H8M1 proves:
//   - H3: Unicode case-length changes (Ⱥ 2->3 bytes, İ 2->1 byte) never panic or corrupt </body>;
//   - M1: HTML-encoded multi-param href (&amp;) redirects to the real unescaped query string;
//   - H8: click tokens cannot forge opens; repeated hits deduplicate to 1 event;
//     and tracking events are inserted with fanned_out_at set so they never enter
//     or starve FanOutWebhookEvents.
func TestTrackHardeningH3H8M1(t *testing.T) {
	mux, db, tenantID := setupTrackingMux(t)
	msgID := insertRealMessage(t, db, tenantID)
	h := &emails.EmailHandler{TrackingSecret: []byte("s3cret"), TrackingBaseURL: "https://track.example.com"}

	// H3: Ⱥ (2 bytes -> ⱥ 3 bytes) used to panic with slice bounds out of range;
	// Turkish İ (2 bytes -> i 1 byte) used to slice into preceding markup.
	out1, err := h.InjectTracking(tenantID, msgID, "bob@example.com", "ȺȺȺȺȺȺȺȺ</body>", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if indexOf(out1, `<img src="https://track.example.com/track/open/`) < 0 || out1[len(out1)-len("</body>"):] != "</body>" {
		t.Fatalf("H3 Ⱥ output corrupted: %q", out1)
	}
	out2, err := h.InjectTracking(tenantID, msgID, "bob@example.com", "<p>İstanbul</p></BODY>", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if indexOf(out2, "<p>İstanbul</p><img ") < 0 || out2[len(out2)-len("</BODY>"):] != "</BODY>" {
		t.Fatalf("H3 Turkish İ output corrupted: %q", out2)
	}

	// M1: HTML-escaped &amp; in href must be decoded before signing so click
	// redirects to ?a=1&b=2 instead of ?a=1&amp;b=2.
	clickHTML, err := h.InjectTracking(tenantID, msgID, "bob@example.com", `<a href="https://example.com/reset?a=1&amp;b=2">reset</a>`, true, true)
	if err != nil {
		t.Fatal(err)
	}
	clickStart := indexOf(clickHTML, "/track/click/")
	clickTok := clickHTML[clickStart+len("/track/click/"):]
	clickTok = clickTok[:indexOf(clickTok, `"`)]
	openStart := indexOf(clickHTML, "/track/open/")
	openTok := clickHTML[openStart+len("/track/open/"):]
	openTok = openTok[:indexOf(openTok, `"`)]

	// H8: Using a click token on /track/open must NOT record an opened event.
	recForged := doRaw(t, mux, "GET", "/track/open/"+clickTok, "", nil)
	if recForged.Code != http.StatusOK {
		t.Fatalf("forged open status = %d", recForged.Code)
	}
	events, err := db.ListMessageEvents(context.Background(), msgID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == database.EventOpened {
			t.Fatal("click token forged an opened event on /track/open")
		}
	}

	// H8 + M1: Click twice -> redirects to unescaped URL and deduplicates to 1 clicked event.
	for range 2 {
		rec := doRaw(t, mux, "GET", "/track/click/"+clickTok, "", nil)
		if rec.Code != http.StatusFound {
			t.Fatalf("click status = %d", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "https://example.com/reset?a=1&b=2" {
			t.Fatalf("M1 redirect = %q, want unescaped ?a=1&b=2", loc)
		}
	}
	// Open twice -> deduplicates to 1 opened event.
	for range 2 {
		rec := doRaw(t, mux, "GET", "/track/open/"+openTok, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("open status = %d", rec.Code)
		}
	}
	events, err = db.ListMessageEvents(context.Background(), msgID)
	if err != nil {
		t.Fatal(err)
	}
	var opens, clicks int
	for _, e := range events {
		switch e.Type {
		case database.EventOpened:
			opens++
		case database.EventClicked:
			clicks++
		}
	}
	if opens != 1 || clicks != 1 {
		t.Fatalf("expected deduplicated opens=1 clicks=1, got opens=%d clicks=%d", opens, clicks)
	}

	// H8: Tracking events must already have fanned_out_at set so FanOutWebhookEvents
	// ignores them (only the initial queued event from insertRealMessage may be pending).
	if _, err := db.FanOutWebhookEvents(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	// Record another distinct click and verify FanOutWebhookEvents sees 0 pending events.
	clickHTML2, err := h.InjectTracking(tenantID, msgID, "bob@example.com", `<a href="https://example.com/second">two</a>`, false, true)
	if err != nil {
		t.Fatal(err)
	}
	s2 := indexOf(clickHTML2, "/track/click/")
	t2 := clickHTML2[s2+len("/track/click/"):]
	t2 = t2[:indexOf(t2, `"`)]
	if rec := doRaw(t, mux, "GET", "/track/click/"+t2, "", nil); rec.Code != http.StatusFound {
		t.Fatalf("second click = %d", rec.Code)
	}
	fan, err := db.FanOutWebhookEvents(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if fan.Events != 0 {
		t.Fatalf("tracking event entered webhook fan-out queue: fan.Events = %d, want 0", fan.Events)
	}
}
