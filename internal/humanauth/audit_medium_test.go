package humanauth

import (
	"context"
	"encoding/base32"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type captureMailer struct {
	mu   sync.Mutex
	sent []struct{ to, subject, text, html string }
}

func (m *captureMailer) SendSystemEmail(_ context.Context, to, subject, text, html string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, struct{ to, subject, text, html string }{to, subject, text, html})
	return nil
}

func (m *captureMailer) lastToken(prefix string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.sent) - 1; i >= 0; i-- {
		txt := m.sent[i].text
		idx := strings.Index(txt, prefix)
		if idx >= 0 {
			rest := txt[idx+len(prefix):]
			if nl := strings.IndexAny(rest, " \n\r\t"); nl >= 0 {
				return rest[:nl]
			}
			return rest
		}
	}
	return ""
}

// TestInvitedSignupMarksEmailVerifiedAndUnverifiedCannotCreateOrg proves M3.
func TestInvitedSignupMarksEmailVerifiedAndUnverifiedCannotCreateOrg(t *testing.T) {
	db := newTestDB(t)
	mailer := &captureMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Unverified signup cannot create an organization when verification is required.
	ownerSess, err := svc.SignUp(ctx, "Owner", "owner@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateOrganization(ctx, ownerSess.Human.ID, "Unverified Org", ""); !errors.Is(err, ErrEmailNotVerified) {
		t.Fatalf("unverified CreateOrganization = %v, want ErrEmailNotVerified", err)
	}

	// Verify owner, create org, invite a new user.
	verifyTok := mailer.lastToken("/verify-email?token=")
	if verifyTok == "" {
		t.Fatal("missing verification token")
	}
	if err := svc.VerifyEmail(ctx, verifyTok); err != nil {
		t.Fatal(err)
	}
	org, err := svc.CreateOrganization(ctx, ownerSess.Human.ID, "Acme", "")
	if err != nil {
		t.Fatalf("verified CreateOrganization failed: %v", err)
	}
	if err := svc.InviteToOrganization(ctx, ownerSess.Human.ID, org.ID, "invitee@example.com"); err != nil {
		t.Fatal(err)
	}
	invTok := mailer.lastToken("/accept-invite?token=")
	if invTok == "" {
		t.Fatal("missing invite token")
	}

	// Invited user signs up via the emailed token -> email_verified_at MUST be set.
	invRes, err := svc.AcceptOrgInvitation(ctx, invTok, "", "Invitee", "Hunter22hunter!")
	if err != nil {
		t.Fatalf("AcceptOrgInvitation failed: %v", err)
	}
	if invRes.Session == nil || invRes.Session.Human.EmailVerifiedAt == nil {
		t.Fatal("invited user created with email_verified_at = NULL (would be locked out)")
	}
	// Reload from DB to prove persistence and ability to access org-gated actions.
	reloaded, err := db.GetHuman(ctx, invRes.Session.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.EmailVerifiedAt == nil {
		t.Fatal("persisted invited user has email_verified_at = NULL")
	}
}

// TestVerifyMFAConcurrencyEnforcesMaxAttemptsWithoutTOCTOU proves M4.
func TestVerifyMFAConcurrencyEnforcesMaxAttemptsWithoutTOCTOU(t *testing.T) {
	f := newMFAService(t)
	ctx := context.Background()

	sess, err := f.svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	enr, err := f.svc.EnrollMFA(ctx, sess.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enr.Secret)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := f.svc.VerifyAccessToken(ctx, sess.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	now := *f.clock
	f.mu.Unlock()
	code0 := hotp(key, uint64(now.Unix()/30), 6)
	if err := f.svc.ConfirmMFA(ctx, sess.Human.ID, claims.SessionID, code0); err != nil {
		t.Fatal(err)
	}

	// Advance one TOTP step and log in to obtain an MFA challenge.
	f.advance(30 * time.Second)
	_, err = f.svc.Login(ctx, "ada@example.com", "Hunter22hunter!")
	var mfaReq *MFARequiredError
	if !errors.As(err, &mfaReq) {
		t.Fatalf("expected MFARequiredError, got %v", err)
	}

	// Burn 4 of the 5 allowed attempts first so only 1 attempt remains, then
	// fire 8 concurrent wrong guesses at the boundary. Without FOR UPDATE on
	// mfa_challenges, concurrent transactions all read failed_attempts=4 and
	// push failed_attempts past MFAChallengeMaxAttempts (5).
	for range MFAChallengeMaxAttempts - 1 {
		if _, err := f.svc.VerifyMFA(ctx, mfaReq.ChallengeToken, "000000"); !errors.Is(err, ErrMFAChallengeInvalid) {
			t.Fatalf("expected invalid on wrong code, got %v", err)
		}
	}
	const racers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _ = f.svc.VerifyMFA(ctx, mfaReq.ChallengeToken, "000000")
		}()
	}
	close(start)
	wg.Wait()

	// The challenge MUST have recorded at most MFAChallengeMaxAttempts (5)
	// failed attempts (not 12!) and be burned (used_at set), so even a valid
	// TOTP code is now rejected.
	c, err := f.svc.db.GetMFAChallengeByHash(ctx, hashRawToken(mfaReq.ChallengeToken))
	if err != nil {
		t.Fatal(err)
	}
	if c.FailedAttempts > MFAChallengeMaxAttempts {
		t.Fatalf("TOCTOU bypass: failed_attempts = %d, want <= %d", c.FailedAttempts, MFAChallengeMaxAttempts)
	}
	if c.UsedAt == nil {
		t.Fatal("expected challenge to be burned after max attempts")
	}
	f.mu.Lock()
	now = *f.clock
	f.mu.Unlock()
	validCode := hotp(key, uint64(now.Unix()/30), 6)
	if _, err := f.svc.VerifyMFA(ctx, mfaReq.ChallengeToken, validCode); !errors.Is(err, ErrMFAChallengeInvalid) {
		t.Fatalf("valid code on burned challenge = %v, want ErrMFAChallengeInvalid", err)
	}
}

// TestResetPasswordInvalidatesSiblingTokensAndMFAChallenges proves M5.
func TestResetPasswordInvalidatesSiblingTokensAndMFAChallenges(t *testing.T) {
	f := newMFAService(t)
	mailer := &captureMailer{}
	f.svc.mailer = mailer
	f.svc.dashboardBaseURL = "https://app.example.com"
	ctx := context.Background()

	sess, err := f.svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	enr, err := f.svc.EnrollMFA(ctx, sess.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enr.Secret)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := f.svc.VerifyAccessToken(ctx, sess.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	now := *f.clock
	f.mu.Unlock()
	if err := f.svc.ConfirmMFA(ctx, sess.Human.ID, claims.SessionID, hotp(key, uint64(now.Unix()/30), 6)); err != nil {
		t.Fatal(err)
	}

	// Open a pending MFA challenge.
	f.advance(30 * time.Second)
	_, err = f.svc.Login(ctx, "ada@example.com", "Hunter22hunter!")
	var mfaReq *MFARequiredError
	if !errors.As(err, &mfaReq) {
		t.Fatalf("expected MFARequiredError, got %v", err)
	}

	// Issue two password reset tokens.
	if err := f.svc.ForgotPassword(ctx, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	tok1 := mailer.lastToken("/reset-password?token=")
	if err := f.svc.ForgotPassword(ctx, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	tok2 := mailer.lastToken("/reset-password?token=")
	if tok1 == "" || tok2 == "" || tok1 == tok2 {
		t.Fatalf("expected two distinct reset tokens, got %q and %q", tok1, tok2)
	}

	// Reset password with tok2 -> tok1 AND the pending MFA challenge MUST both be invalidated.
	if err := f.svc.ResetPassword(ctx, tok2, "NewSecurePass9!"); err != nil {
		t.Fatalf("ResetPassword failed: %v", err)
	}
	if err := f.svc.ResetPassword(ctx, tok1, "AnotherPass99!"); !errors.Is(err, ErrPasswordResetTokenInvalid) {
		t.Fatalf("sibling reset token accepted: err=%v, want ErrPasswordResetTokenInvalid", err)
	}
	f.mu.Lock()
	now = *f.clock
	f.mu.Unlock()
	if _, err := f.svc.VerifyMFA(ctx, mfaReq.ChallengeToken, hotp(key, uint64(now.Unix()/30), 6)); !errors.Is(err, ErrMFAChallengeInvalid) {
		t.Fatalf("pre-reset MFA challenge survived ResetPassword: err=%v, want ErrMFAChallengeInvalid", err)
	}
}
