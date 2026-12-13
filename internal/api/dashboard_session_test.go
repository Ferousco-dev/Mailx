package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// doOrg is d.do for the web app: a browser session acting for org.
func (d dashAPI) doOrg(t *testing.T, method, path, token, org string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(OrgHeader, org)
	rec := httptest.NewRecorder()
	d.mux.ServeHTTP(rec, req)
	return rec
}

// The web app reaches the tenant API with a session plus the org header:
// owners can write, members can read, outsiders and stale sessions get
// nothing, and a session without the header is not an API key (DEC-265).
func TestDashboardSessionReachesTenantAPI(t *testing.T) {
	d := newDashAPI(t)
	f := newDashFixture(t, d)

	if rec := d.doOrg(t, "POST", "/v1/domains", f.owner.AccessToken, f.orgID, map[string]any{"name": "acme.com"}); rec.Code != http.StatusCreated {
		t.Fatalf("owner add domain: %d %s", rec.Code, rec.Body)
	}
	if rec := d.doOrg(t, "GET", "/v1/domains", f.member.AccessToken, f.orgID, nil); rec.Code != http.StatusOK {
		t.Fatalf("member list domains: %d %s", rec.Code, rec.Body)
	}
	if rec := d.doOrg(t, "POST", "/v1/domains", f.member.AccessToken, f.orgID, map[string]any{"name": "bob.com"}); rec.Code != http.StatusForbidden || errCode(t, rec) != "insufficient_scope" {
		t.Fatalf("member add domain: want 403 insufficient_scope, got %d %s", rec.Code, rec.Body)
	}
	if rec := d.doOrg(t, "GET", "/v1/domains", f.outsider.AccessToken, f.orgID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider: want 404, got %d %s", rec.Code, rec.Body)
	}
	if rec := d.do(t, "GET", "/v1/domains", f.owner.AccessToken, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session without org header must not pass as an API key: %d", rec.Code)
	}
	if rec := d.doOrg(t, "GET", "/v1/domains", "not-a-token", f.orgID, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("garbage token: want 401, got %d", rec.Code)
	}
	if rec := d.do(t, "POST", "/v1/auth/logout", "", map[string]any{"refresh_token": f.owner.RefreshToken}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := d.doOrg(t, "GET", "/v1/domains", f.owner.AccessToken, f.orgID, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after logout: want 401, got %d", rec.Code)
	}
}

// A new account must confirm its email before it can act on an org: the
// dashboard API, key minting and CLI approval all refuse until then.
func TestUnverifiedOwnerIsRefused(t *testing.T) {
	d := newDashAPI(t)
	ctx := context.Background()
	s, err := d.svc.SignUp(ctx, "New", "new@example.com", "hunter22hunter")
	if err != nil {
		t.Fatal(err)
	}
	org, err := d.svc.CreateOrganization(ctx, s.Human.ID, "Fresh", "")
	if err != nil {
		t.Fatal(err)
	}
	if rec := d.doOrg(t, "GET", "/v1/domains", s.AccessToken, org.ID, nil); rec.Code != http.StatusForbidden || errCode(t, rec) != "email_not_verified" {
		t.Fatalf("dashboard API: want 403 email_not_verified, got %d %s", rec.Code, rec.Body)
	}
	if rec := d.do(t, "POST", "/v1/orgs/"+org.ID+"/api-keys", s.AccessToken, map[string]any{"name": "k", "scopes": []string{"emails:send"}}); rec.Code != http.StatusForbidden || errCode(t, rec) != "email_not_verified" {
		t.Fatalf("api key: want 403 email_not_verified, got %d %s", rec.Code, rec.Body)
	}
	start := startCLILogin(t, d)
	code := start["user_code"].(string)
	if rec := d.do(t, "POST", "/v1/cli/login/"+code+"/approve", s.AccessToken, map[string]any{"tenant_id": org.ID}); rec.Code != http.StatusForbidden || errCode(t, rec) != "email_not_verified" {
		t.Fatalf("cli approve: want 403 email_not_verified, got %d %s", rec.Code, rec.Body)
	}
	markVerified(t, d.db, s.Human.ID)
	if rec := d.doOrg(t, "GET", "/v1/domains", s.AccessToken, org.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("after verifying: %d %s", rec.Code, rec.Body)
	}
}

// A server that cannot send the confirmation link must not lock new
// accounts out: the gate is off and /v1/me says so (DEC-265).
func TestNoMailerMeansNoVerificationGate(t *testing.T) {
	d := newDashAPIWith(t, false)
	ctx := context.Background()
	s, err := d.svc.SignUp(ctx, "Solo", "solo@example.com", "hunter22hunter")
	if err != nil {
		t.Fatal(err)
	}
	org, err := d.svc.CreateOrganization(ctx, s.Human.ID, "Solo", "")
	if err != nil {
		t.Fatal(err)
	}
	rec := d.do(t, "GET", "/v1/me", s.AccessToken, nil)
	var me map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if rec.Code != http.StatusOK || me["email_verification_required"] != false {
		t.Fatalf("/v1/me: %d %s", rec.Code, rec.Body)
	}
	if rec := d.doOrg(t, "GET", "/v1/domains", s.AccessToken, org.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("dashboard API without a mailer: %d %s", rec.Code, rec.Body)
	}
	if rec := d.do(t, "POST", "/v1/orgs/"+org.ID+"/api-keys", s.AccessToken, map[string]any{"name": "k", "scopes": []string{"emails:send"}}); rec.Code != http.StatusCreated {
		t.Fatalf("api key without a mailer: %d %s", rec.Code, rec.Body)
	}
}
