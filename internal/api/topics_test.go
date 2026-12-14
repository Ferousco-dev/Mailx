package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ferousco-dev/mailx/internal/api/emails"
	"github.com/Ferousco-dev/mailx/internal/api/tracker"
	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

// TestSubscriptionTopicsPerTopicUnsubscribeIsolation proves Item 15:
// unsubscribing from one topic ("newsletter") blocks further newsletter emails
// while still allowing emails for other topics ("receipts").
func TestSubscriptionTopicsPerTopicUnsubscribeIsolation(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant := newTestTenant(t, db)
	verifyTestDomain(t, db, tenant.ID, "example.com")
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("0123456789abcdef0123456789abcdef")
	eh := emails.NewEmailHandler(db, store)
	eh.TrackingBaseURL = "https://track.example.com"
	eh.TrackingSecret = secret
	th := &tracker.TrackHandler{DB: db, Secret: secret}
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(ctx, tenant.ID, "k", []string{
		string(auth.ScopeEmailsSend), string(auth.ScopeAudiencesRead), string(auth.ScopeAudiencesWrite),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rawMux := newMux(eh, authSvc, func() error { return nil }, routeServices{track: th})
	mux := authInjector{next: rawMux, token: gen.Raw}

	// Create two topics: newsletter and receipts.
	mkTopic := func(name string) database.SubscriptionTopic {
		rec := doRaw(t, mux, "POST", "/v1/topics", "application/json", []byte(`{"name":"`+name+`"}`))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create topic %s = %d %s", name, rec.Code, rec.Body.String())
		}
		var out database.SubscriptionTopic
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	news := mkTopic("newsletter")
	receipts := mkTopic("receipts")

	// Send a newsletter email with unsubscribe: true.
	sRec := doRaw(t, mux, "POST", "/v1/emails", "application/json", []byte(`{
		"from":"news@example.com","to":["alice@dest.example"],"subject":"Issue 1","text":"hi",
		"unsubscribe":true,"topic_id":"`+news.ID+`"
	}`))
	if sRec.Code != http.StatusAccepted {
		t.Fatalf("send newsletter 1 = %d %s", sRec.Code, sRec.Body.String())
	}
	var sent emails.Email
	_ = json.Unmarshal(sRec.Body.Bytes(), &sent)
	stored, err := store.Load(sent.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(stored.Raw)
	prefix := "https://track.example.com/unsubscribe/"
	idx := strings.Index(raw, prefix)
	if idx < 0 {
		t.Fatalf("missing unsubscribe URL in:\n%s", raw)
	}
	rest := raw[idx+len(prefix):]
	token := rest[:strings.IndexByte(rest, '>')]

	// One-click POST unsubscribes alice from newsletter ONLY (not globally!).
	postW := httptest.NewRecorder()
	rawMux.ServeHTTP(postW, httptest.NewRequest("POST", "/unsubscribe/"+token, strings.NewReader("List-Unsubscribe=One-Click")))
	if postW.Code != http.StatusOK {
		t.Fatalf("POST /unsubscribe = %d %s", postW.Code, postW.Body.String())
	}

	// Sending another newsletter email to alice is blocked (422 all_recipients_suppressed).
	blocked := doRaw(t, mux, "POST", "/v1/emails", "application/json", []byte(`{
		"from":"news@example.com","to":["alice@dest.example"],"subject":"Issue 2","text":"hi",
		"topic_id":"`+news.ID+`"
	}`))
	if blocked.Code != http.StatusUnprocessableEntity {
		t.Fatalf("newsletter after topic unsubscribe = %d %s, want 422", blocked.Code, blocked.Body.String())
	}

	// Sending a receipt email to alice STILL succeeds (202)!
	allowed := doRaw(t, mux, "POST", "/v1/emails", "application/json", []byte(`{
		"from":"billing@example.com","to":["alice@dest.example"],"subject":"Receipt #1","text":"paid",
		"topic_id":"`+receipts.ID+`"
	}`))
	if allowed.Code != http.StatusAccepted {
		t.Fatalf("receipt after newsletter unsubscribe = %d %s, want 202", allowed.Code, allowed.Body.String())
	}

	// Resubscribe alice to newsletter via DELETE /v1/topics/{id}/unsubscribes/{email}.
	resub := doRaw(t, mux, "DELETE", "/v1/topics/"+news.ID+"/unsubscribes/alice@dest.example", "", nil)
	if resub.Code != http.StatusNoContent {
		t.Fatalf("resubscribe = %d %s, want 204", resub.Code, resub.Body.String())
	}
	again := doRaw(t, mux, "POST", "/v1/emails", "application/json", []byte(`{
		"from":"news@example.com","to":["alice@dest.example"],"subject":"Issue 3","text":"back",
		"topic_id":"`+news.ID+`"
	}`))
	if again.Code != http.StatusAccepted {
		t.Fatalf("newsletter after resubscribe = %d %s, want 202", again.Code, again.Body.String())
	}
}
