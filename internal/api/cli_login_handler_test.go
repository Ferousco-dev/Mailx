package api

import (
	"net/http"
	"testing"
)

func startCLILogin(t *testing.T, d dashAPI) map[string]any {
	t.Helper()
	rec := d.do(t, "POST", "/v1/cli/login", "", map[string]any{"client_name": "ada-laptop"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	return decodeJSON(t, rec)
}

func pollCLILogin(t *testing.T, d dashAPI, device string) (int, map[string]any) {
	t.Helper()
	rec := d.do(t, "POST", "/v1/cli/login/token", "", map[string]any{"device_code": device})
	return rec.Code, decodeJSON(t, rec)
}

func cliErr(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

// The whole browser login: start, poll (pending), approve while signed in,
// collect a working key once, and never again.
func TestCLIBrowserLogin(t *testing.T) {
	d := newDashAPI(t)
	f := newDashFixture(t, d)
	start := startCLILogin(t, d)
	device := start["device_code"].(string)
	code := start["user_code"].(string)
	if len(code) != 9 || code[4] != '-' {
		t.Fatalf("user_code = %q, want XXXX-XXXX", code)
	}
	if got := start["verification_url"].(string); got == "" {
		t.Fatal("no verification_url")
	}

	if status, body := pollCLILogin(t, d, device); status != http.StatusBadRequest || cliErr(body) != "authorization_pending" {
		t.Fatalf("first poll: %d %v", status, body)
	}

	// The approval page: a signed-in person sees the computer's name.
	rec := d.do(t, "GET", "/v1/cli/login/"+code, f.owner.AccessToken, nil)
	if rec.Code != http.StatusOK || decodeJSON(t, rec)["client_name"] != "ada-laptop" {
		t.Fatalf("view: %d %s", rec.Code, rec.Body)
	}
	// Not signed in: no access.
	if rec := d.do(t, "GET", "/v1/cli/login/"+code, "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("view without token: %d", rec.Code)
	}
	// A member who is not an owner cannot approve; an outsider cannot see the org.
	if rec := d.do(t, "POST", "/v1/cli/login/"+code+"/approve", f.member.AccessToken, map[string]any{"tenant_id": f.orgID}); rec.Code != http.StatusForbidden {
		t.Fatalf("member approve: %d %s", rec.Code, rec.Body)
	}
	if rec := d.do(t, "POST", "/v1/cli/login/"+code+"/approve", f.outsider.AccessToken, map[string]any{"tenant_id": f.orgID}); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider approve: %d %s", rec.Code, rec.Body)
	}
	// Lower case and no dash still match what the person typed.
	typed := "/v1/cli/login/" + code[:4] + code[5:]
	if rec := d.do(t, "POST", typed+"/approve", f.owner.AccessToken, map[string]any{"tenant_id": f.orgID}); rec.Code != http.StatusOK {
		t.Fatalf("owner approve: %d %s", rec.Code, rec.Body)
	}

	status, body := pollCLILogin(t, d, device)
	if status != http.StatusOK {
		t.Fatalf("collect: %d %v", status, body)
	}
	key := body["api_key"].(string)
	if body["tenant_id"] != f.orgID || body["tenant_name"] != "Acme" {
		t.Fatalf("collect body: %v", body)
	}
	if got := d.callDomains(t, key); got != http.StatusOK {
		t.Fatalf("new key on /v1/domains: %d", got)
	}
	// Collected once: the device code is now dead, and so is the user code.
	if status, body := pollCLILogin(t, d, device); status != http.StatusBadRequest || cliErr(body) != "expired_token" {
		t.Fatalf("second collect: %d %v", status, body)
	}
	if rec := d.do(t, "GET", "/v1/cli/login/"+code, f.owner.AccessToken, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("view after use: %d", rec.Code)
	}
}

func TestCLIBrowserLoginDeniedAndUnknown(t *testing.T) {
	d := newDashAPI(t)
	f := newDashFixture(t, d)
	start := startCLILogin(t, d)
	code := start["user_code"].(string)
	if rec := d.do(t, "POST", "/v1/cli/login/"+code+"/deny", f.owner.AccessToken, nil); rec.Code != http.StatusOK {
		t.Fatalf("deny: %d %s", rec.Code, rec.Body)
	}
	if status, body := pollCLILogin(t, d, start["device_code"].(string)); status != http.StatusBadRequest || cliErr(body) != "access_denied" {
		t.Fatalf("poll after deny: %d %v", status, body)
	}
	// Denied codes cannot be approved afterwards.
	if rec := d.do(t, "POST", "/v1/cli/login/"+code+"/approve", f.owner.AccessToken, map[string]any{"tenant_id": f.orgID}); rec.Code != http.StatusNotFound {
		t.Fatalf("approve after deny: %d", rec.Code)
	}
	if status, body := pollCLILogin(t, d, "not-a-real-device-code"); status != http.StatusBadRequest || cliErr(body) != "expired_token" {
		t.Fatalf("unknown device: %d %v", status, body)
	}
}

// Logout ends the access token at once, not when it expires (DEC-262);
// refreshing retires the old access token too.
func TestLogoutKillsAccessTokenImmediately(t *testing.T) {
	d := newDashAPI(t)
	rec := d.do(t, "POST", "/v1/auth/signup", "", map[string]any{"name": "Ada", "email": "ada-out@example.com", "password": "Hunter22hunter!", "accept_terms": true})
	if rec.Code != http.StatusCreated {
		t.Fatalf("signup: %d %s", rec.Code, rec.Body)
	}
	s := decodeJSON(t, rec)
	access, refresh := s["access_token"].(string), s["refresh_token"].(string)
	if rec := d.do(t, "GET", "/v1/me", access, nil); rec.Code != http.StatusOK {
		t.Fatalf("me before refresh: %d", rec.Code)
	}

	rec = d.do(t, "POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": refresh})
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	s = decodeJSON(t, rec)
	if rec := d.do(t, "GET", "/v1/me", access, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old access token after refresh: %d, want 401", rec.Code)
	}
	access, refresh = s["access_token"].(string), s["refresh_token"].(string)
	if rec := d.do(t, "GET", "/v1/me", access, nil); rec.Code != http.StatusOK {
		t.Fatalf("new access token: %d", rec.Code)
	}

	if rec := d.do(t, "POST", "/v1/auth/logout", "", map[string]any{"refresh_token": refresh}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := d.do(t, "GET", "/v1/me", access, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("access token after logout: %d, want 401", rec.Code)
	}
	if rec := d.do(t, "POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": refresh}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("refresh token after logout: %d, want 401", rec.Code)
	}
}
