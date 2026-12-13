package humanauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// fakeGoogle is an httptest TLS server standing in for Google's token and
// userinfo endpoints (mirrors internal/billing's fake-Paystack approach).
type fakeGoogle struct {
	srv           *httptest.Server
	sub, email    string
	emailVerified bool
	tokenStatus   int
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	f := &fakeGoogle{sub: "g-123", email: "Grace@Example.com", emailVerified: true, tokenStatus: http.StatusOK}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code") != "good-code" || r.Form.Get("client_secret") != "shh" || r.Form.Get("grant_type") != "authorization_code" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(f.tokenStatus)
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "at-1", "token_type": "Bearer"})
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sub": f.sub, "email": f.email, "email_verified": f.emailVerified, "name": "Grace Hopper", "picture": "https://img.example/g.png"})
	})
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGoogle) provider() *OAuthProvider {
	p := GoogleProvider("cid", "shh", "https://api.mailx.test")
	p.AuthURL, p.TokenURL, p.UserInfoURL = f.srv.URL+"/auth", f.srv.URL+"/token", f.srv.URL+"/userinfo"
	p.HTTPClient = f.srv.Client()
	return p
}

// startState begins a sign-in from the sign-up page (Terms accepted).
func startState(t *testing.T, svc *Service) string { return startStateWith(t, svc, true) }

func startStateWith(t *testing.T, svc *Service, acceptTerms bool) string {
	t.Helper()
	u, err := svc.StartOAuth(context.Background(), "google", acceptTerms)
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	q := pu.Query()
	if q.Get("redirect_uri") != "https://api.mailx.test/v1/auth/oauth/google/callback" || q.Get("client_id") != "cid" || q.Get("state") == "" {
		t.Fatalf("bad authorization url %s", u)
	}
	return q.Get("state")
}

func TestOAuthNewAccountLinkAndState(t *testing.T) {
	fg := newFakeGoogle(t)
	db := newTestDB(t)
	svc, err := NewService(db, testSecret(), WithOAuthProvider(fg.provider()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// New account created.
	s1, err := svc.CompleteOAuth(ctx, "google", "good-code", startState(t, svc))
	if err != nil || s1.AccessToken == "" || s1.Human.Email != "Grace@Example.com" {
		t.Fatalf("new account: %v %+v", err, s1.Human)
	}
	// The provider verified the email, so the account starts confirmed and
	// can use the dashboard without a confirmation email (DEC-265).
	if h, err := db.GetHuman(ctx, s1.Human.ID); err != nil || h.EmailVerifiedAt == nil {
		t.Fatalf("oauth account should start verified: %v %+v", err, h.EmailVerifiedAt)
	}
	// OAuth-created account has no usable password.
	if _, err := svc.Login(ctx, "grace@example.com", "!oauth-no-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("oauth account password login: %v", err)
	}
	// Same identity again -> same human.
	s2, err := svc.CompleteOAuth(ctx, "google", "good-code", startState(t, svc))
	if err != nil || s2.Human.ID != s1.Human.ID {
		t.Fatalf("repeat login: %v", err)
	}

	// An existing PASSWORD account is NEVER auto-linked (CodeRabbit CWE-287,
	// PR #26): silently linking here would let an attacker who pre-registers
	// a victim's email with a password they control capture the victim's own
	// later OAuth login onto the attacker's account.
	if _, err := svc.SignUp(ctx, "Alan", "alan@example.com", "Password123!"); err != nil {
		t.Fatal(err)
	}
	fg.sub, fg.email = "g-456", "ALAN@example.com"
	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", startState(t, svc)); !errors.Is(err, ErrOAuthAccountRequiresPasswordLogin) {
		t.Fatalf("expected ErrOAuthAccountRequiresPasswordLogin, got %v", err)
	}
	// The password account must be entirely untouched by the refused attempt.
	if _, err := svc.Login(ctx, "alan@example.com", "Password123!"); err != nil {
		t.Fatalf("password account should be unaffected by the refused link: %v", err)
	}

	// An account that has NEVER had a real password (only ever reached via
	// OAuth, still carrying unusablePasswordHash) IS safely auto-linkable by
	// email - a different provider_user_id for the same OAuth-only account
	// (e.g. Google issuing a new internal id) must still link, not refuse.
	fg.sub, fg.email = "g-789", "Grace@Example.com"
	s4, err := svc.CompleteOAuth(ctx, "google", "good-code", startState(t, svc))
	if err != nil || s4.Human.ID != s1.Human.ID {
		t.Fatalf("re-link of a password-less account: %v got %s want %s", err, s4.Human.ID, s1.Human.ID)
	}

	// State: missing, unknown, reused, wrong provider.
	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", ""); !errors.Is(err, ErrOAuthStateInvalid) {
		t.Fatalf("missing state: %v", err)
	}
	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", "deadbeef"); !errors.Is(err, ErrOAuthStateInvalid) {
		t.Fatalf("unknown state: %v", err)
	}
	st := startState(t, svc)
	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", st); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", st); !errors.Is(err, ErrOAuthStateInvalid) {
		t.Fatalf("reused state: %v", err)
	}
	// Expired state.
	st = startState(t, svc)
	svc.now = func() time.Time { return time.Now().UTC().Add(OAuthStateTTL + time.Minute) }
	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", st); !errors.Is(err, ErrOAuthStateInvalid) {
		t.Fatalf("expired state: %v", err)
	}
}

func TestOAuthProviderErrorsAndNotConfigured(t *testing.T) {
	fg := newFakeGoogle(t)
	svc, err := NewService(newTestDB(t), testSecret(), WithOAuthProvider(fg.provider()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := svc.CompleteOAuth(ctx, "google", "bad-code", startState(t, svc)); !errors.Is(err, ErrOAuthProvider) {
		t.Fatalf("bad code: %v", err)
	}
	if _, err := svc.CompleteOAuth(ctx, "google", "", startState(t, svc)); !errors.Is(err, ErrOAuthProvider) {
		t.Fatalf("denied consent: %v", err)
	}
	fg.tokenStatus = http.StatusInternalServerError
	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", startState(t, svc)); !errors.Is(err, ErrOAuthProvider) {
		t.Fatalf("provider 500: %v", err)
	}
	fg.tokenStatus, fg.emailVerified = http.StatusOK, false
	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", startState(t, svc)); !errors.Is(err, ErrOAuthProvider) {
		t.Fatalf("unverified email: %v", err)
	}
	if _, err := svc.StartOAuth(ctx, "github", true); !errors.Is(err, ErrOAuthProviderNotConfigured) {
		t.Fatalf("github not configured: %v", err)
	}
	if _, err := svc.CompleteOAuth(ctx, "github", "x", "y"); !errors.Is(err, ErrOAuthProviderNotConfigured) {
		t.Fatalf("github callback not configured: %v", err)
	}
	// Non-https endpoints are rejected at construction.
	p := fg.provider()
	p.TokenURL = "http://evil.example/token"
	if _, err := NewService(newTestDB(t), testSecret(), WithOAuthProvider(p)); err == nil {
		t.Fatal("http token endpoint accepted")
	}
}

// OAuth must never bypass MFA on an MFA-enabled (linked) account.
func TestOAuthRespectsMFA(t *testing.T) {
	f := newMFAService(t)
	fg := newFakeGoogle(t)
	WithOAuthProvider(fg.provider())(f.svc)
	ctx := context.Background()
	// The account must be OAuth-created (no real password - see
	// ErrOAuthAccountRequiresPasswordLogin) for a SECOND OAuth login on the
	// SAME identity to reach the MFA check at all.
	sess, err := f.svc.CompleteOAuth(ctx, "google", "good-code", startState(t, f.svc))
	if err != nil {
		t.Fatal(err)
	}
	enr, err := f.svc.EnrollMFA(ctx, sess.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ConfirmMFA(ctx, sess.Human.ID, "", codeAt(t, enr.Secret, *f.clock)); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.CompleteOAuth(ctx, "google", "good-code", startState(t, f.svc))
	var mfa *MFARequiredError
	if !errors.As(err, &mfa) {
		t.Fatalf("oauth on MFA account returned %v, want MFARequiredError", err)
	}
}

// A sign-in that did not start with the Terms accepted can reach an existing
// account but never create one, and the mark can't be added to a state later.
func TestOAuthCreatesAccountOnlyWithTermsAccepted(t *testing.T) {
	fg := newFakeGoogle(t)
	db := newTestDB(t)
	svc, err := NewService(db, testSecret(), WithOAuthProvider(fg.provider()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", startStateWith(t, svc, false)); !errors.Is(err, ErrTermsNotAccepted) {
		t.Fatalf("new account without terms: got %v, want ErrTermsNotAccepted", err)
	}
	if _, err := db.GetHumanByEmail(ctx, "grace@example.com"); err == nil {
		t.Fatal("an account was created without the terms accepted")
	}

	// Adding the mark to a state from the login page makes it unknown.
	plain := startStateWith(t, svc, false)
	if _, err := svc.CompleteOAuth(ctx, "google", "good-code", plain+termsMark); !errors.Is(err, ErrOAuthStateInvalid) {
		t.Fatalf("tampered state: got %v, want ErrOAuthStateInvalid", err)
	}

	// With the terms accepted the account is created...
	s1, err := svc.CompleteOAuth(ctx, "google", "good-code", startStateWith(t, svc, true))
	if err != nil {
		t.Fatalf("new account with terms: %v", err)
	}
	// ...and later sign-ins from the login page (no box) reach it.
	s2, err := svc.CompleteOAuth(ctx, "google", "good-code", startStateWith(t, svc, false))
	if err != nil || s2.Human.ID != s1.Human.ID {
		t.Fatalf("existing account from login page: %v", err)
	}
}
