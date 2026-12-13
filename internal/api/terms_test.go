package api

import (
	"net/http"
	"testing"
)

func termsErr(t *testing.T, body map[string]any) string {
	t.Helper()
	e, _ := body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// Every way of creating an account needs the Terms and Privacy policy accepted,
// checked by the server (the web form's checkbox is only the first line).
func TestCreatingAnAccountNeedsTheTerms(t *testing.T) {
	d := newDashAPI(t)
	signup := map[string]any{"name": "Ada", "email": "terms@example.com", "password": "Hunter22hunter!"}

	rec := d.do(t, "POST", "/v1/auth/signup", "", signup)
	if rec.Code != http.StatusUnprocessableEntity || termsErr(t, decodeJSON(t, rec)) != "terms_not_accepted" {
		t.Fatalf("sign-up without terms: %d %s", rec.Code, rec.Body)
	}
	signup["accept_terms"] = false
	if rec := d.do(t, "POST", "/v1/auth/signup", "", signup); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("sign-up with accept_terms false: %d", rec.Code)
	}
	// Nothing was created: the same email can still sign up once they agree.
	signup["accept_terms"] = true
	if rec := d.do(t, "POST", "/v1/auth/signup", "", signup); rec.Code != http.StatusCreated {
		t.Fatalf("sign-up with terms: %d %s", rec.Code, rec.Body)
	}

	// Accepting an invite as a new person (no session) also needs the terms.
	invite := map[string]any{"token": "any-token", "name": "Carol", "password": "Hunter22hunter!"}
	rec = d.do(t, "POST", "/v1/orgs/invites/accept", "", invite)
	if rec.Code != http.StatusUnprocessableEntity || termsErr(t, decodeJSON(t, rec)) != "terms_not_accepted" {
		t.Fatalf("invite without terms: %d %s", rec.Code, rec.Body)
	}
	invite["accept_terms"] = true
	rec = d.do(t, "POST", "/v1/orgs/invites/accept", "", invite)
	if code := termsErr(t, decodeJSON(t, rec)); code == "terms_not_accepted" {
		t.Fatalf("invite with terms was still refused for the terms")
	}
}

// A badly formed email never creates an account, even when the form is skipped.
func TestSignupRefusesABadEmail(t *testing.T) {
	d := newDashAPI(t)
	for _, email := range []string{"kjenkjfnje", "ada@localhost", "ada@"} {
		rec := d.do(t, "POST", "/v1/auth/signup", "", map[string]any{"name": "Ada", "email": email, "password": "Hunter22hunter!", "accept_terms": true})
		if rec.Code != http.StatusUnprocessableEntity || termsErr(t, decodeJSON(t, rec)) != "invalid_email" {
			t.Fatalf("sign-up with %q: %d %s", email, rec.Code, rec.Body)
		}
	}
}

// Every way of setting a password applies the same rule.
func TestNewPasswordsNeedCapitalNumberAndSymbol(t *testing.T) {
	d := newDashAPI(t)
	for _, pw := range []string{"hunter22hunter", "Hunterhunter!", "hunter22hunter!", "Hunter22hunter"} {
		rec := d.do(t, "POST", "/v1/auth/signup", "", map[string]any{"name": "Ada", "email": "pw@example.com", "password": pw, "accept_terms": true})
		if rec.Code != http.StatusUnprocessableEntity || termsErr(t, decodeJSON(t, rec)) != "weak_password" {
			t.Fatalf("sign-up with %q: %d %s", pw, rec.Code, rec.Body)
		}
	}
	rec := d.do(t, "POST", "/v1/orgs/invites/accept", "", map[string]any{"token": "any", "name": "Carol", "password": "weakpassword", "accept_terms": true})
	if termsErr(t, decodeJSON(t, rec)) == "" {
		t.Fatalf("invite accept: %d %s", rec.Code, rec.Body)
	}
	rec = d.do(t, "POST", "/v1/auth/reset-password", "", map[string]any{"token": "any", "new_password": "weakpassword"})
	if rec.Code != http.StatusUnprocessableEntity || termsErr(t, decodeJSON(t, rec)) != "weak_password" {
		t.Fatalf("reset with a weak password: %d %s", rec.Code, rec.Body)
	}
}
