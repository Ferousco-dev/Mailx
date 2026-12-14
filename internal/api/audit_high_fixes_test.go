package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/emails"
	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/idempotency"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

// TestAudienceMembersPaginationTerminatesWhenContactOlderThanMembership proves H10:
// when contacts are created BEFORE being added to an audience (the normal case),
// keyset pagination uses m.created_at rather than c.created_at and visits every
// member exactly once without looping infinitely.
func TestAudienceMembersPaginationTerminatesWhenContactOlderThanMembership(t *testing.T) {
	db := newTestDB(t)
	tenant := newTestTenant(t, db)
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(context.Background(), tenant.ID, "k", []string{
		string(auth.ScopeAudiencesRead), string(auth.ScopeAudiencesWrite),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := authInjector{next: newMux(emails.NewEmailHandler(db, store), authSvc, func() error { return nil }), token: gen.Raw}
	ctx := context.Background()

	aud, err := db.CreateAudience(ctx, database.NewAudience{TenantID: tenant.ID, Name: "news"})
	if err != nil {
		t.Fatal(err)
	}
	// Create 3 contacts first, then add them to the audience in separate
	// transactions so PostgreSQL's microsecond clock guarantees m.created_at >
	// c.created_at for every contact.
	ids := make([]string, 3)
	for i, addr := range []string{"c1@example.com", "c2@example.com", "c3@example.com"} {
		c, err := db.CreateContact(ctx, database.NewContact{TenantID: tenant.ID, Email: addr})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = c.ID
	}
	for _, cid := range ids {
		if err := db.AddAudienceMember(ctx, tenant.ID, aud.ID, cid); err != nil {
			t.Fatal(err)
		}
	}

	seen := map[string]bool{}
	cursor := ""
	for page := range 10 {
		path := "/v1/audiences/" + aud.ID + "/contacts?limit=1"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		rec := doRaw(t, mux, "GET", path, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("page %d: status %d %s", page, rec.Code, rec.Body.String())
		}
		var body struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			NextCursor *string `json:"next_cursor"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, item := range body.Data {
			if seen[item.ID] {
				t.Fatalf("pagination looped and repeated contact %s on page %d", item.ID, page)
			}
			seen[item.ID] = true
		}
		if body.NextCursor == nil || *body.NextCursor == "" {
			break
		}
		cursor = *body.NextCursor
	}
	if len(seen) != 3 {
		t.Fatalf("visited %d contacts, want 3 (seen=%v)", len(seen), seen)
	}
}

// TestEmailIdempotencyPollVerifiesFingerprintAndHandlesRelease proves H9:
//   - if an in-progress claim is released and re-claimed/completed by a different
//     payload while another caller polls, the poller returns 409 conflict instead
//     of returning the wrong email's ID;
//   - if the claim is simply released (not re-claimed), the poller returns 503
//     instead of 500 internal_error.
func TestEmailIdempotencyPollVerifiesFingerprintAndHandlesRelease(t *testing.T) {
	db := newTestDB(t)
	tenant := newTestTenant(t, db)
	verifyTestDomain(t, db, tenant.ID, "example.com")
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(context.Background(), tenant.ID, "k", []string{string(auth.ScopeEmailsSend)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := authInjector{next: newMux(emails.NewEmailHandler(db, store), authSvc, func() error { return nil }), token: gen.Raw}
	ctx := context.Background()

	req1Body := `{"from":"sender@example.com","to":["a@example.com"],"subject":"one","text":"body one"}`
	var parsed1 map[string]any
	_ = json.Unmarshal([]byte(req1Body), &parsed1)
	// Seed an in-progress claim with req1's exact fingerprint via a pre-send or
	// direct DB claim matching the handler's fingerprint.
	// Better: send a real request with key K1 first? No, we want it in_progress!
	// Compute exact fingerprint using the same struct shape by letting req2 hit
	// an existing in_progress claim with a DIFFERENT fingerprint? Wait: if it
	// already has a different fingerprint at initial ClaimIdempotencyKey, it
	// immediately returns 409! To hit the POLL path, initial claim must have
	// the SAME fingerprint, then while polling, it gets released and completed
	// with a DIFFERENT fingerprint.
	fp1, err := idempotency.Fingerprint(struct {
		From        string            `json:"from"`
		To          []string          `json:"to"`
		Cc          []string          `json:"cc"`
		Bcc         []string          `json:"bcc"`
		ReplyTo     string            `json:"reply_to"`
		Subject     string            `json:"subject"`
		HTML        string            `json:"html"`
		Text        string            `json:"text"`
		TemplateID  string            `json:"template_id"`
		Variables   map[string]string `json:"variables"`
		ScheduledAt *string           `json:"scheduled_at"`
		TrackOpens  bool              `json:"track_opens"`
		TrackClicks bool              `json:"track_clicks"`
	}{From: "sender@example.com", To: []string{"a@example.com"}, Subject: "one", Text: "body one"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	rec, owned, err := db.ClaimIdempotencyKey(ctx, tenant.ID, idempotency.OperationEmailsCreate, "k-swap", fp1, now.Add(time.Hour), now.Add(-time.Minute))
	if err != nil || !owned {
		t.Fatalf("seed claim = (%+v, %v, %v)", rec, owned, err)
	}

	postWithKey := func(body, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/emails", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	// Start polling request for payload 1 while we release k-swap and send a
	// DIFFERENT email (payload 2) with the same Idempotency-Key so k-swap
	// transitions to completed with a different fingerprint and real msgID.
	req2Body := `{"from":"sender@example.com","to":["other@example.com"],"subject":"two","text":"body two"}`
	go func() {
		time.Sleep(40 * time.Millisecond)
		_ = db.ReleaseIdempotencyClaim(ctx, tenant.ID, idempotency.OperationEmailsCreate, "k-swap", fp1, rec.CreatedAt)
		r2 := postWithKey(req2Body, "k-swap")
		if r2.Code != http.StatusAccepted {
			t.Errorf("second payload send = %d %s", r2.Code, r2.Body.String())
		}
	}()

	res := postWithKey(req1Body, "k-swap")
	if res.Code != http.StatusConflict {
		t.Fatalf("polled swapped fingerprint = %d %s, want 409 conflict", res.Code, res.Body.String())
	}

	// Case 2: Claim is simply released while poller waits -> 503 (NOT 500!).
	rec2, owned, err := db.ClaimIdempotencyKey(ctx, tenant.ID, idempotency.OperationEmailsCreate, "k-rel", fp1, now.Add(time.Hour), now.Add(-time.Minute))
	if err != nil || !owned {
		t.Fatalf("seed claim2 = (%+v, %v, %v)", rec2, owned, err)
	}
	go func() {
		time.Sleep(40 * time.Millisecond)
		_ = db.ReleaseIdempotencyClaim(ctx, tenant.ID, idempotency.OperationEmailsCreate, "k-rel", fp1, rec2.CreatedAt)
	}()
	res2 := postWithKey(req1Body, "k-rel")
	if res2.Code != http.StatusServiceUnavailable {
		t.Fatalf("polled released claim = %d %s, want 503", res2.Code, res2.Body.String())
	}
}

// TestBroadcastIdempotencyPollVerifiesFingerprintAndHandlesRelease proves H9
// on POST /v1/broadcasts as well as POST /v1/emails.
func TestBroadcastIdempotencyPollVerifiesFingerprintAndHandlesRelease(t *testing.T) {
	db := newTestDB(t)
	tenant := newTestTenant(t, db)
	verifyTestDomain(t, db, tenant.ID, "example.com")
	ctx := context.Background()
	aud, err := db.CreateAudience(ctx, database.NewAudience{TenantID: tenant.ID, Name: "news"})
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := db.CreateTemplate(ctx, database.NewTemplate{TenantID: tenant.ID, Name: "t", Subject: "hi", Text: "body"})
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(ctx, tenant.ID, "k", []string{string(auth.ScopeBroadcastsWrite)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := authInjector{next: newMux(emails.NewEmailHandler(db, store), authSvc, func() error { return nil }), token: gen.Raw}

	fp1, err := idempotency.Fingerprint(struct {
		Name       string            `json:"name"`
		AudienceID string            `json:"audience_id"`
		TemplateID string            `json:"template_id"`
		From       string            `json:"from"`
		ReplyTo    string            `json:"reply_to"`
		Variables  map[string]string `json:"variables"`
		SendAt     *string           `json:"send_at"`
	}{Name: "camp-1", AudienceID: aud.ID, TemplateID: tmpl.ID, From: "news@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	body1 := `{"name":"camp-1","audience_id":"` + aud.ID + `","template_id":"` + tmpl.ID + `","from":"news@example.com"}`
	body2 := `{"name":"camp-2","audience_id":"` + aud.ID + `","template_id":"` + tmpl.ID + `","from":"news@example.com"}`

	postWithKey := func(body, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/broadcasts", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	now := time.Now().UTC()
	rec, owned, err := db.ClaimIdempotencyKey(ctx, tenant.ID, idempotency.OperationBroadcastsCreate, "bk-swap", fp1, now.Add(time.Hour), now.Add(-time.Minute))
	if err != nil || !owned {
		t.Fatalf("seed claim = (%+v, %v, %v)", rec, owned, err)
	}
	go func() {
		time.Sleep(40 * time.Millisecond)
		_ = db.ReleaseIdempotencyClaim(ctx, tenant.ID, idempotency.OperationBroadcastsCreate, "bk-swap", fp1, rec.CreatedAt)
		r2 := postWithKey(body2, "bk-swap")
		if r2.Code != http.StatusAccepted {
			t.Errorf("second broadcast send = %d %s", r2.Code, r2.Body.String())
		}
	}()
	res := postWithKey(body1, "bk-swap")
	if res.Code != http.StatusConflict {
		t.Fatalf("broadcast polled swapped fingerprint = %d %s, want 409", res.Code, res.Body.String())
	}

	rec2, owned, err := db.ClaimIdempotencyKey(ctx, tenant.ID, idempotency.OperationBroadcastsCreate, "bk-rel", fp1, now.Add(time.Hour), now.Add(-time.Minute))
	if err != nil || !owned {
		t.Fatalf("seed claim2 = (%+v, %v, %v)", rec2, owned, err)
	}
	go func() {
		time.Sleep(40 * time.Millisecond)
		_ = db.ReleaseIdempotencyClaim(ctx, tenant.ID, idempotency.OperationBroadcastsCreate, "bk-rel", fp1, rec2.CreatedAt)
	}()
	res2 := postWithKey(body1, "bk-rel")
	if res2.Code != http.StatusServiceUnavailable {
		t.Fatalf("broadcast polled released claim = %d %s, want 503", res2.Code, res2.Body.String())
	}
}

// TestWebhookCreateAcceptsEmailComplainedOverHTTP proves H2 end-to-end.
func TestWebhookCreateAcceptsEmailComplainedOverHTTP(t *testing.T) {
	db := newTestDB(t)
	tenant := newTestTenant(t, db)
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(context.Background(), tenant.ID, "k", []string{string(auth.ScopeWebhooksWrite)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := authInjector{next: newMux(emails.NewEmailHandler(db, store), authSvc, func() error { return nil }), token: gen.Raw}
	rec := doRaw(t, mux, "POST", "/v1/webhooks", "application/json", []byte(`{"url":"https://93.184.216.34/c","events":["email.complained"]}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /v1/webhooks email.complained = %d %s, want 201", rec.Code, rec.Body.String())
	}
}
