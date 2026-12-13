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
	"github.com/Ferousco-dev/mailx/internal/humanauth"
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
