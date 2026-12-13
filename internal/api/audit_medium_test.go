package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Ferousco-dev/mailx/internal/api/emails"
	"github.com/Ferousco-dev/mailx/internal/api/limits"
	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/humanauth"
	"github.com/Ferousco-dev/mailx/internal/ratelimit"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

// TestCLILogoutRevokesAPIKeyAndRemovedOwnerCannotMintCLIKey proves M6.
func TestCLILogoutRevokesAPIKeyAndRemovedOwnerCannotMintCLIKey(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(db, nil)
	humanSvc, err := humanauth.NewService(db, []byte("test-jwt-secret-must-be-32-bytes!!"))
	if err != nil {
		t.Fatal(err)
	}
	mux := newMux(emails.NewEmailHandler(db, store), authSvc, func() error { return nil }, routeServices{
		humanAuth:    humanSvc,
		dashboardURL: "https://app.example.com",
	})

	// 1) POST /v1/cli/logout revokes the calling API key immediately.
	tenant := newTestTenant(t, db)
	gen, _, err := authSvc.Create(ctx, tenant.ID, "cli-test", []string{string(auth.ScopeEmailsRead)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/v1/cli/logout", nil)
	req.Header.Set("Authorization", "Bearer "+gen.Raw)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("POST /v1/cli/logout = %d %s, want 204", w.Code, w.Body.String())
	}
	// Subsequent request with the same key MUST fail 401.
	req2 := httptest.NewRequest("GET", "/v1/emails", nil)
	req2.Header.Set("Authorization", "Bearer "+gen.Raw)
	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, req2)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key still accepted: %d %s, want 401", w2.Code, w2.Body.String())
	}

	// 2) An approved CLI login whose approving human is no longer an owner of
	// the organization must NOT mint an API key on /v1/cli/login/token.
	ownerSess, err := humanSvc.SignUp(ctx, "Owner", "cli-owner@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	org, err := humanSvc.CreateOrganization(ctx, ownerSess.Human.ID, "CLI Org", "")
	if err != nil {
		t.Fatal(err)
	}
	removedHuman, err := humanSvc.SignUp(ctx, "Former", "former-owner@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	login, err := db.CreateCLILogin(ctx, "laptop", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	// Record approval under removedHuman (simulating an owner removed between
	// Approve and Token collection).
	if err := db.ApproveCLILogin(ctx, login.UserCode, org.ID, removedHuman.Human.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	tokReq := httptest.NewRequest("POST", "/v1/cli/login/token", strings.NewReader(`{"device_code":"`+login.DeviceCode+`"}`))
	tokReq.Header.Set("Content-Type", "application/json")
	tokW := httptest.NewRecorder()
	mux.ServeHTTP(tokW, tokReq)
	if tokW.Code != http.StatusBadRequest {
		t.Fatalf("removed owner CLI token poll = %d %s, want 400 access_denied", tokW.Code, tokW.Body.String())
	}
	var errBody struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(tokW.Body.Bytes(), &errBody)
	if errBody.Error.Code != "access_denied" {
		t.Fatalf("error code = %q, want access_denied", errBody.Error.Code)
	}
}

// TestBatchAccepts60ItemsUnderDefaultPolicy proves M13: DefaultPolicy's
// KeyRequestBurst (100) allows valid 52-100 item batches instead of rejecting
// them with 422 batch_too_large.
func TestBatchAccepts60ItemsUnderDefaultPolicy(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant := newTestTenant(t, db)
	verifyTestDomain(t, db, tenant.ID, "example.com")
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
	t.Cleanup(func() { _ = rdb.Close() })
	rl := ratelimit.NewStore(rdb, fmt.Sprintf("m13_%d", time.Now().UnixNano()))
	abuse := &limits.AbuseControls{Limiter: rl, Policy: ratelimit.DefaultPolicy()}
	eh := emails.NewEmailHandler(db, store)
	eh.Abuse = abuse
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(ctx, tenant.ID, "k", []string{string(auth.ScopeEmailsSend)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := authInjector{next: newMux(eh, authSvc, func() error { return nil }, routeServices{abuse: abuse}), token: gen.Raw}

	items := make([]string, 60)
	for i := range items {
		items[i] = fmt.Sprintf(`{"from":"a@example.com","to":["u%d@dest.example"],"subject":"s","text":"body"}`, i)
	}
	body := `{"emails":[` + strings.Join(items, ",") + `]}`
	rec := doRaw(t, mux, "POST", "/v1/emails/batch", "application/json", []byte(body))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("60-item batch under DefaultPolicy = %d %s, want 202", rec.Code, rec.Body.String())
	}
}

// TestHumanAuthHandlersNeverLeakInternalErrors proves M15.
func TestHumanAuthHandlersNeverLeakInternalErrors(t *testing.T) {
	db := newTestDB(t)
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(db, nil)
	humanSvc, err := humanauth.NewService(db, []byte("test-jwt-secret-must-be-32-bytes!!"))
	if err != nil {
		t.Fatal(err)
	}
	mux := newMux(emails.NewEmailHandler(db, store), authSvc, func() error { return nil }, routeServices{
		humanAuth: humanSvc,
	})

	// Missing name on signup should return a plain message without "humanauth:".
	req := httptest.NewRequest("POST", "/v1/auth/signup", strings.NewReader(`{"name":"","email":"a@example.com","password":"Hunter22hunter!","accept_terms":true}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("signup missing name = %d %s, want 422", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "humanauth:") {
		t.Fatalf("raw internal prefix leaked in response: %s", w.Body.String())
	}

	// Invite with no mailer configured should return plain 500 without "humanauth:".
	sess, err := humanSvc.SignUp(context.Background(), "Owner", "m15-owner@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	org, err := humanSvc.CreateOrganization(context.Background(), sess.Human.ID, "Org", "")
	if err != nil {
		t.Fatal(err)
	}
	invReq := httptest.NewRequest("POST", "/v1/orgs/"+org.ID+"/invites", strings.NewReader(`{"email":"x@example.com"}`))
	invReq.Header.Set("Content-Type", "application/json")
	invReq.Header.Set("Authorization", "Bearer "+sess.AccessToken)
	invW := httptest.NewRecorder()
	mux.ServeHTTP(invW, invReq)
	if invW.Code != http.StatusInternalServerError {
		t.Fatalf("invite without mailer = %d %s, want 500", invW.Code, invW.Body.String())
	}
	if strings.Contains(invW.Body.String(), "humanauth:") {
		t.Fatalf("raw internal error leaked in invite response: %s", invW.Body.String())
	}
}
