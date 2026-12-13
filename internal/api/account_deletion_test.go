package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/emails"
	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/humanauth"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

func extractTokenFromText(t *testing.T, text, marker string) string {
	t.Helper()
	i := strings.Index(text, marker)
	if i < 0 {
		t.Fatalf("marker %q not found in email text: %q", marker, text)
	}
	rest := text[i+len(marker):]
	if end := strings.IndexAny(rest, " \r\n\"'<>"); end >= 0 {
		rest = rest[:end]
	}
	if rest == "" {
		t.Fatalf("empty token after marker %q", marker)
	}
	return rest
}

func startFakeGitHubOAuthServer(t *testing.T, ghID, email, name string) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "gh-tok"})
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 42, "login": ghID, "name": name, "email": email})
		case "/user/emails":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"email": email, "primary": true, "verified": true}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestDeleteAccountBlocksAllRoutesAndSupportsUndo proves end-to-end:
//   - confirmation requires email + password;
//   - old live access token stops working at once;
//   - API keys created by the user stop working at once;
//   - password login, GitHub OAuth, reset-password, invite-accept, and CLI login
//     all fail with the same plain message as a wrong password / access denial;
//   - confirmation email carries a single-use 30-day undo link that restores sign-in.
func TestDeleteAccountBlocksAllRoutesAndSupportsUndo(t *testing.T) {
	db := newTestDB(t)
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mailer := &captureMailer{}
	ghSrv := startFakeGitHubOAuthServer(t, "ada", "ada-del@example.com", "Ada")
	ghProvider := humanauth.GitHubProvider("cid", "csec", "https://api.mailx.test")
	ghProvider.TokenURL = ghSrv.URL + "/token"
	ghProvider.UserInfoURL = ghSrv.URL + "/user"
	ghProvider.EmailsURL = ghSrv.URL + "/user/emails"
	ghProvider.HTTPClient = ghSrv.Client()

	svc, err := humanauth.NewService(db, []byte("test-secret-at-least-32-bytes-long!!"),
		humanauth.WithMailer(mailer),
		humanauth.WithDashboardBaseURL("https://app.mailx.test"),
		humanauth.WithOAuthProvider(ghProvider),
	)
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(db, nil)
	mux := newMux(emails.NewEmailHandler(db, store), authSvc, func() error { return nil }, routeServices{humanAuth: svc})
	d := dashAPI{mux: mux, db: db, svc: svc}
	ctx := context.Background()

	// 1. Sign up, verify email, create solo org, mint an API key, approve a CLI login,
	//    and request a password reset BEFORE deleting the account.
	const pass = "Hunter22hunter!"
	sess, err := svc.SignUp(ctx, "Ada", "ada-del@example.com", pass)
	if err != nil {
		t.Fatal(err)
	}
	verifyTok := extractTokenFromText(t, mailer.sent[len(mailer.sent)-1].body, "/verify-email?token=")
	if err := svc.VerifyEmail(ctx, verifyTok); err != nil {
		t.Fatal(err)
	}
	org, err := svc.CreateOrganization(ctx, sess.Human.ID, "Ada Solo", "")
	if err != nil {
		t.Fatal(err)
	}
	keyRec := d.do(t, "POST", "/v1/orgs/"+org.ID+"/api-keys", sess.AccessToken, map[string]any{
		"name": "ci", "scopes": []string{"emails:read"},
	})
	if keyRec.Code != http.StatusCreated {
		t.Fatalf("create key = %d %s", keyRec.Code, keyRec.Body.String())
	}
	var createdKey struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(keyRec.Body.Bytes(), &createdKey)

	// Start & approve a CLI login before deletion.
	cliStart := d.do(t, "POST", "/v1/cli/login", "", map[string]string{"client_name": "mac"})
	if cliStart.Code != http.StatusCreated {
		t.Fatalf("cli start = %d %s", cliStart.Code, cliStart.Body.String())
	}
	var cliResp struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
	}
	_ = json.Unmarshal(cliStart.Body.Bytes(), &cliResp)
	if rec := d.do(t, "POST", "/v1/cli/login/"+cliResp.UserCode+"/approve", sess.AccessToken, map[string]string{"tenant_id": org.ID}); rec.Code != http.StatusOK {
		t.Fatalf("cli approve = %d %s", rec.Code, rec.Body.String())
	}

	// Issue a password reset token before deletion.
	if err := svc.ForgotPassword(ctx, "ada-del@example.com"); err != nil {
		t.Fatal(err)
	}
	resetTok := extractTokenFromText(t, mailer.sent[len(mailer.sent)-1].body, "/reset-password?token=")

	// Also invite ada-del@example.com from another org before deletion.
	otherSess, err := svc.SignUp(ctx, "Other", "other-inv@example.com", pass)
	if err != nil {
		t.Fatal(err)
	}
	otherVerify := extractTokenFromText(t, mailer.sent[len(mailer.sent)-1].body, "/verify-email?token=")
	if err := svc.VerifyEmail(ctx, otherVerify); err != nil {
		t.Fatal(err)
	}
	otherOrg, err := svc.CreateOrganization(ctx, otherSess.Human.ID, "Other Org", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InviteToOrganization(ctx, otherSess.Human.ID, otherOrg.ID, "ada-del@example.com"); err != nil {
		t.Fatal(err)
	}
	inviteTok := extractTokenFromText(t, mailer.sent[len(mailer.sent)-1].body, "/accept-invite?token=")

	// 2. Confirm wrong email / wrong password are refused.
	if rec := d.do(t, "POST", "/v1/me/delete", sess.AccessToken, map[string]string{
		"email": "wrong@example.com", "password": pass,
	}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong email confirm = %d, want 422", rec.Code)
	}
	if rec := d.do(t, "POST", "/v1/me/delete", sess.AccessToken, map[string]string{
		"email": "ada-del@example.com", "password": "WrongPassword1!",
	}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password confirm = %d, want 401", rec.Code)
	}

	// 3. Request deletion with valid credentials -> 200 and confirmation email sent.
	beforeMail := len(mailer.sent)
	delRec := d.do(t, "POST", "/v1/me/delete", sess.AccessToken, map[string]string{
		"email": "ada-del@example.com", "password": pass,
	})
	if delRec.Code != http.StatusOK {
		t.Fatalf("POST /v1/me/delete = %d %s", delRec.Code, delRec.Body.String())
	}
	if len(mailer.sent) != beforeMail+1 {
		t.Fatalf("expected 1 confirmation email, got %d new emails", len(mailer.sent)-beforeMail)
	}
	undoTok := extractTokenFromText(t, mailer.sent[len(mailer.sent)-1].body, "/restore-account?token=")

	// 4. Old live access token stops working AT ONCE.
	if rec := d.do(t, "GET", "/v1/me", sess.AccessToken, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old access token GET /v1/me = %d, want 401", rec.Code)
	}
	// 5. User's API key stops working AT ONCE.
	if rec := d.do(t, "GET", "/v1/emails", createdKey.Key, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked API key GET /v1/emails = %d, want 401", rec.Code)
	}
	// 6. Password login fails with the exact same plain error as a wrong password.
	wrongLogin := d.do(t, "POST", "/v1/auth/login", "", map[string]string{"email": "noone@example.com", "password": "WrongPassword1!"})
	delLogin := d.do(t, "POST", "/v1/auth/login", "", map[string]string{"email": "ada-del@example.com", "password": pass})
	if delLogin.Code != wrongLogin.Code || delLogin.Code != http.StatusUnauthorized {
		t.Fatalf("deleted login = %d (wrong=%d), want 401", delLogin.Code, wrongLogin.Code)
	}
	if !strings.Contains(delLogin.Body.String(), "invalid email or password") {
		t.Fatalf("deleted login body = %s, want generic invalid email or password", delLogin.Body.String())
	}
	// 7. GitHub OAuth sign-in fails with the same plain message as a wrong password.
	startRec := d.do(t, "GET", "/v1/auth/oauth/github/start", "", nil)
	var startBody struct {
		URL string `json:"authorization_url"`
	}
	_ = json.Unmarshal(startRec.Body.Bytes(), &startBody)
	u, _ := url.Parse(startBody.URL)
	state := u.Query().Get("state")
	cbRec := d.do(t, "GET", "/v1/auth/oauth/github/callback?code=abc&state="+url.QueryEscape(state), "", nil)
	if cbRec.Code != http.StatusUnauthorized || !strings.Contains(cbRec.Body.String(), "invalid email or password") {
		t.Fatalf("deleted GitHub OAuth = %d %s, want 401 invalid email or password", cbRec.Code, cbRec.Body.String())
	}
	// 8. Reset-password with pre-delete token fails with the same plain message.
	resetRec := d.do(t, "POST", "/v1/auth/reset-password", "", map[string]string{
		"token": resetTok, "new_password": "NewPassword1!", "confirm_password": "NewPassword1!",
	})
	if resetRec.Code != http.StatusUnauthorized || !strings.Contains(resetRec.Body.String(), "invalid email or password") {
		t.Fatalf("deleted reset-password = %d %s, want 401 invalid email or password", resetRec.Code, resetRec.Body.String())
	}
	// 9. Invite-accept fails (pending invite cancelled on delete; and inviting again also fails on accept).
	invRec := d.do(t, "POST", "/v1/orgs/invites/accept", "", map[string]any{
		"token": inviteTok, "name": "Ada", "password": pass, "accept_terms": true,
	})
	if invRec.Code == http.StatusOK {
		t.Fatalf("pre-delete invite accept unexpectedly succeeded: %s", invRec.Body.String())
	}
	// Create a fresh invite after deletion and try to accept it -> same plain message as wrong password.
	if err := svc.InviteToOrganization(ctx, otherSess.Human.ID, otherOrg.ID, "ada-del@example.com"); err != nil {
		t.Fatal(err)
	}
	freshInviteTok := extractTokenFromText(t, mailer.sent[len(mailer.sent)-1].body, "/accept-invite?token=")
	invRec2 := d.do(t, "POST", "/v1/orgs/invites/accept", "", map[string]any{
		"token": freshInviteTok, "name": "Ada", "password": pass, "accept_terms": true,
	})
	if invRec2.Code != http.StatusUnauthorized || !strings.Contains(invRec2.Body.String(), "invalid email or password") {
		t.Fatalf("deleted invite-accept = %d %s, want 401 invalid email or password", invRec2.Code, invRec2.Body.String())
	}
	// 10. CLI login poll fails and mints no key.
	cliPoll := d.do(t, "POST", "/v1/cli/login/token", "", map[string]string{"device_code": cliResp.DeviceCode})
	if cliPoll.Code == http.StatusOK {
		t.Fatalf("deleted CLI login poll unexpectedly succeeded: %s", cliPoll.Body.String())
	}

	// 11. Undo via confirmation email link restores the account, and is single-use.
	undoRec := d.do(t, "POST", "/v1/auth/cancel-deletion", "", map[string]string{"token": undoTok})
	if undoRec.Code != http.StatusOK {
		t.Fatalf("cancel-deletion = %d %s", undoRec.Code, undoRec.Body.String())
	}
	undoRec2 := d.do(t, "POST", "/v1/auth/cancel-deletion", "", map[string]string{"token": undoTok})
	if undoRec2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("replayed cancel-deletion = %d, want 422", undoRec2.Code)
	}
	// Sign-in works again after undo.
	loginAgain := d.do(t, "POST", "/v1/auth/login", "", map[string]string{"email": "ada-del@example.com", "password": pass})
	if loginAgain.Code != http.StatusOK {
		t.Fatalf("login after restore = %d %s", loginAgain.Code, loginAgain.Body.String())
	}
}

func TestDeleteAccountOwnerWithOtherMembersRefusedAndConcurrentRequestsOneWinner(t *testing.T) {
	d := newDashAPI(t)
	f := newDashFixture(t, d)

	// Owner with another member is refused with 409 must_transfer_ownership.
	rec := d.do(t, "POST", "/v1/me/delete", f.owner.AccessToken, map[string]string{
		"email": f.owner.Human.Email, "password": "Hunter22hunter!",
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "must_transfer_ownership") {
		t.Fatalf("owner with members delete = %d %s, want 409 must_transfer_ownership", rec.Code, rec.Body.String())
	}

	// Outsider with no shared workspace: 8 concurrent delete requests -> exactly 1 succeeds (200).
	const racers = 8
	start := make(chan struct{})
	var okCount atomic.Int32
	var wg sync.WaitGroup
	for range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r := d.do(t, "POST", "/v1/me/delete", f.outsider.AccessToken, map[string]string{
				"email": f.outsider.Human.Email, "password": "Hunter22hunter!",
			})
			if r.Code == http.StatusOK {
				okCount.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if okCount.Load() != 1 {
		t.Fatalf("concurrent delete winners = %d, want 1", okCount.Load())
	}
}

func TestPurgedAccountEmailCannotBeReusedViaSignupHTTP(t *testing.T) {
	d := newDashAPIWith(t, false)
	ctx := context.Background()
	const email = "forever-gone@example.com"
	const pass = "Hunter22hunter!"
	sess, err := d.svc.SignUp(ctx, "Gone", email, pass)
	if err != nil {
		t.Fatal(err)
	}
	rec := d.do(t, "POST", "/v1/me/delete", sess.AccessToken, map[string]string{
		"email": email, "password": pass,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	// Run purge past 30 days.
	res, err := d.db.PurgeDeletedAccounts(ctx, time.Now().UTC().Add(31*24*time.Hour), 50, nil)
	if err != nil || res.AccountsPurged != 1 {
		t.Fatalf("purge = (%+v, %v), want 1", res, err)
	}
	// Re-signing up with the same email after permanent purge must be refused.
	signupRec := d.do(t, "POST", "/v1/auth/signup", "", map[string]any{
		"name": "New", "email": email, "password": pass, "accept_terms": true,
	})
	if signupRec.Code != http.StatusConflict {
		t.Fatalf("re-signup after purge = %d %s, want 409", signupRec.Code, signupRec.Body.String())
	}
}
