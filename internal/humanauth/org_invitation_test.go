package humanauth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/database"
)

func extractInviteToken(t *testing.T, text string) string {
	t.Helper()
	idx := strings.Index(text, "token=")
	if idx == -1 {
		t.Fatalf("no token= in invite email body: %q", text)
	}
	raw := text[idx+len("token="):]
	if end := strings.IndexAny(raw, "\n "); end != -1 {
		raw = raw[:end]
	}
	return raw
}

func TestMemberCapEnforcedAtInviteAndAccept(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}
	// Enforcement off (self-hosted): a free org can still invite.
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "one@example.com"); err != nil {
		t.Fatalf("self-hosted invite refused: %v", err)
	}
	db.EnablePlanEnforcement()
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "two@example.com"); !errors.Is(err, database.ErrPlanLimit) {
		t.Fatalf("free org invite under enforcement: want ErrPlanLimit, got %v", err)
	}
	// An invite sent before enforcement cannot be accepted past the cap either.
	raw := extractInviteToken(t, mailer.calls[0].text)
	if _, err := svc.AcceptOrgInvitation(ctx, raw, "", "One", "Hunter22hunter!"); !errors.Is(err, database.ErrPlanLimit) {
		t.Fatalf("accept over cap: want ErrPlanLimit, got %v", err)
	}
}

func TestInviteOwnerOnly(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.SignUp(ctx, "Grace", "grace@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}

	if err := svc.InviteToOrganization(ctx, other.Human.ID, tenant.ID, "invitee@example.com"); !errors.Is(err, ErrNotOrgOwner) {
		t.Fatalf("expected ErrNotOrgOwner for a non-member, got %v", err)
	}

	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com"); err != nil {
		t.Fatalf("expected owner invite to succeed, got %v", err)
	}
	if len(mailer.calls) != 1 || mailer.calls[0].to != "invitee@example.com" {
		t.Fatalf("expected exactly one invite email to invitee@example.com, got %+v", mailer.calls)
	}
	if !strings.Contains(mailer.calls[0].subject, "Acme Inc") {
		t.Fatalf("expected org name in subject, got %q", mailer.calls[0].subject)
	}
}

func TestAcceptInviteExistingAccountMustMatchEmail(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}
	invitee, err := svc.SignUp(ctx, "Grace", "grace@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}

	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com"); err != nil {
		t.Fatal(err)
	}
	raw := extractInviteToken(t, mailer.calls[0].text)

	// Wrong account (Grace's email doesn't match the invitation's).
	if _, err := svc.AcceptOrgInvitation(ctx, raw, invitee.Human.ID, "", ""); !errors.Is(err, ErrOrgInvitationEmailMismatch) {
		t.Fatalf("expected ErrOrgInvitationEmailMismatch, got %v", err)
	}

	// Right account: sign up as the actual invitee, then accept.
	realInvitee, err := svc.SignUp(ctx, "Invitee", "invitee@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	result, err := svc.AcceptOrgInvitation(ctx, raw, realInvitee.Human.ID, "", "")
	if err != nil {
		t.Fatalf("expected accept to succeed for the matching account, got %v", err)
	}
	if result.Session != nil {
		t.Fatal("expected no new session for an already-logged-in caller")
	}
	if result.Tenant.ID != tenant.ID {
		t.Fatalf("unexpected tenant: %+v", result.Tenant)
	}
	orgs, err := svc.ListOrganizationsForHuman(ctx, realInvitee.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(orgs) != 1 || orgs[0].ID != tenant.ID {
		t.Fatalf("expected invitee to have joined the org, got %+v", orgs)
	}

	// Re-accepting the same (now-consumed) token must fail, never double-join.
	if _, err := svc.AcceptOrgInvitation(ctx, raw, realInvitee.Human.ID, "", ""); !errors.Is(err, ErrOrgInvitationInvalid) {
		t.Fatalf("expected ErrOrgInvitationInvalid on reuse, got %v", err)
	}
}

func TestAcceptInviteSignsUpUnknownInvitee(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "newbie@example.com"); err != nil {
		t.Fatal(err)
	}
	raw := extractInviteToken(t, mailer.calls[0].text)

	// No existing session (existingHumanID == ""): must sign up, using the
	// INVITATION's email, not anything client-supplied.
	result, err := svc.AcceptOrgInvitation(ctx, raw, "", "Newbie", "Hunter22hunter!")
	if err != nil {
		t.Fatalf("expected combined signup+accept to succeed, got %v", err)
	}
	if result.Session == nil {
		t.Fatal("expected a fresh session for a newly created account")
	}
	if result.Session.Human.Email != "newbie@example.com" {
		t.Fatalf("expected account email to be the invitation's own address, got %q", result.Session.Human.Email)
	}
	orgs, err := svc.ListOrganizationsForHuman(ctx, result.Session.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(orgs) != 1 || orgs[0].ID != tenant.ID {
		t.Fatalf("expected the new account to have joined the org, got %+v", orgs)
	}

	// Short password must be rejected before any account is created.
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "second@example.com"); err != nil {
		t.Fatal(err)
	}
	raw2 := extractInviteToken(t, mailer.calls[1].text)
	if _, err := svc.AcceptOrgInvitation(ctx, raw2, "", "Someone", "short"); err == nil {
		t.Fatal("expected a short password to be rejected")
	}
}

func TestAcceptInviteExpiredToken(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	current := start
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"),
		WithNow(func() time.Time { return current }))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com"); err != nil {
		t.Fatal(err)
	}
	raw := extractInviteToken(t, mailer.calls[0].text)

	current = start.Add(OrgInvitationTTL + time.Second)
	if _, err := svc.AcceptOrgInvitation(ctx, raw, "", "Invitee", "Hunter22hunter!"); !errors.Is(err, ErrOrgInvitationInvalid) {
		t.Fatalf("expected ErrOrgInvitationInvalid for an expired invitation, got %v", err)
	}
}

func TestAcceptInviteEmailAlreadyTaken(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "taken@example.com"); err != nil {
		t.Fatal(err)
	}
	raw := extractInviteToken(t, mailer.calls[0].text)

	// The invitation's own email gets registered by some other means
	// before the invite is accepted (e.g. a separate signup).
	if _, err := svc.SignUp(ctx, "Someone Else", "taken@example.com", "Hunter22hunter!"); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.AcceptOrgInvitation(ctx, raw, "", "Taken", "Hunter22hunter!"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("expected ErrEmailTaken, got %v", err)
	}

	// The invitation must NOT be consumed by the failed attempt above —
	// database.AcceptOrgInvitationWithSignup runs the email-uniqueness
	// conflict and the accepted_at update in the same transaction, so a
	// conflict rolls back the whole thing, leaving the token still usable
	// (e.g. by the account holder logging in and accepting normally).
	var invited database.OrgInvitation
	invited, err = db.GetOrgInvitationByHash(ctx, hashRawToken(raw))
	if err != nil {
		t.Fatal(err)
	}
	if invited.AcceptedAt != nil {
		t.Fatal("expected the invitation to remain unconsumed after a rolled-back signup conflict")
	}
}

// TestInviteEmailHTMLIsEscaped is a regression test for Greptile's P1
// finding (PR #23): an owner-supplied organization name (or inviter name)
// containing HTML must not reach the invitation email unescaped, since an
// org owner could otherwise inject deceptive content/links into mail MailX
// sends on their behalf.
func TestInviteEmailHTMLIsEscaped(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, `<img src=x onerror=alert(1)>`, "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, `Acme <script>alert(1)</script>`, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com"); err != nil {
		t.Fatal(err)
	}
	htmlBody := mailer.calls[0].html
	if strings.Contains(htmlBody, "<script>") || strings.Contains(htmlBody, "onerror=") {
		t.Fatalf("expected owner-supplied HTML to be escaped, got raw markup in email body: %q", htmlBody)
	}
}

// TestInviteRefusesToSendWithoutDashboardURL is a regression test for
// Greptile's P1 finding (PR #23): a mailer configured without a dashboard
// base URL must not send an unusable relative accept-invite link.
func TestInviteRefusesToSendWithoutDashboardURL(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer)) // no WithDashboardBaseURL
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com"); err == nil {
		t.Fatal("expected InviteToOrganization to refuse to send without a dashboard base URL")
	}
	if len(mailer.calls) != 0 {
		t.Fatalf("expected no email sent, got %d", len(mailer.calls))
	}
}

// TestReInvitingSameAddressInvalidatesThePriorLink is a regression test
// for Greptile's P2 finding (PR #23): re-inviting the same address must
// invalidate the previous still-pending invitation, not leave two
// independently valid accept links outstanding.
func TestReInvitingSameAddressInvalidatesThePriorLink(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com"); err != nil {
		t.Fatal(err)
	}
	firstRaw := extractInviteToken(t, mailer.calls[0].text)

	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com"); err != nil {
		t.Fatal(err)
	}
	secondRaw := extractInviteToken(t, mailer.calls[1].text)

	if _, err := svc.AcceptOrgInvitation(ctx, firstRaw, "", "Invitee", "Hunter22hunter!"); !errors.Is(err, ErrOrgInvitationInvalid) {
		t.Fatalf("expected the first (superseded) invitation link to be invalid, got %v", err)
	}
	if _, err := svc.AcceptOrgInvitation(ctx, secondRaw, "", "Invitee", "Hunter22hunter!"); err != nil {
		t.Fatalf("expected the second (current) invitation link to still work: %v", err)
	}
}

// TestFailedResendDoesNotInvalidateTheWorkingLink is a regression test for
// Greptile's P1 finding on the dedup fix itself (PR #23): a resend whose
// email delivery fails must NOT invalidate the previous, still-working
// invitation - otherwise a transient mailer failure leaves the invitee
// with neither a delivered new link nor a working old one.
func TestFailedResendDoesNotInvalidateTheWorkingLink(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com"); err != nil {
		t.Fatal(err)
	}
	firstRaw := extractInviteToken(t, mailer.calls[0].text)

	mailer.failNext = true
	if err := svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com"); err == nil {
		t.Fatal("expected the simulated send failure to surface as an error")
	}

	// The original invitation must still work: the failed resend's delivery
	// failure must not have invalidated it.
	if _, err := svc.AcceptOrgInvitation(ctx, firstRaw, "", "Invitee", "Hunter22hunter!"); err != nil {
		t.Fatalf("expected the original invitation to still be valid after a failed resend: %v", err)
	}
}

// TestConcurrentResendsNeverInvalidateBothLinks is a regression test for
// Greptile's P1 finding (PR #23): two invitations to the same address sent
// at nearly the same instant must not both end up superseding each other -
// exactly one (the newest) must remain valid, never zero.
func TestConcurrentResendsNeverInvalidateBothLinks(t *testing.T) {
	db := newTestDB(t)
	mailer := &fakeMailer{}
	svc, err := NewService(db, testSecret(), WithMailer(mailer), WithDashboardBaseURL("https://app.mailx.dev"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	confirmEmail(t, db, owner.Human.ID)
	tenant, err := svc.CreateOrganization(ctx, owner.Human.ID, "Acme Inc", "")
	if err != nil {
		t.Fatal(err)
	}

	const n = 5
	done := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			done <- svc.InviteToOrganization(ctx, owner.Human.ID, tenant.ID, "invitee@example.com")
		}()
	}
	for i := 0; i < n; i++ {
		if err := <-done; err != nil {
			t.Fatalf("InviteToOrganization failed: %v", err)
		}
	}

	// Exactly one of the n emailed links must still work: the concurrent
	// supersede updates must never leave zero valid links (nor, by
	// construction, more than one - the dedup policy itself).
	working := 0
	for _, c := range mailer.calls {
		raw := extractInviteToken(t, c.text)
		inv, err := db.GetOrgInvitationByHash(ctx, hashRawToken(raw))
		if err != nil {
			t.Fatal(err)
		}
		if inv.AcceptedAt == nil && inv.ExpiresAt.After(time.Now()) {
			working++
		}
	}
	if working != 1 {
		t.Fatalf("expected exactly 1 working invitation link out of %d sent, got %d", len(mailer.calls), working)
	}
}

// confirmEmail marks a test human's email confirmed, as clicking the link
// would. Owners must be confirmed to invite when a mailer is set (DEC-265).
func confirmEmail(t *testing.T, db *database.DB, humanID string) {
	t.Helper()
	ctx := context.Background()
	tok, err := db.CreateEmailVerificationToken(ctx, humanID, "confirm-"+humanID, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.VerifyEmail(ctx, tok.ID, humanID, time.Now()); err != nil {
		t.Fatal(err)
	}
}
