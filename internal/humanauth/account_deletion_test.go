package humanauth

import (
	"context"
	"errors"
	"testing"
)

func TestRequestAccountDeletionRequiresMFAWhenEnabled(t *testing.T) {
	f := newMFAService(t)
	svc, ctx := f.svc, context.Background()

	const email = "mfa-delete@example.com"
	const pass = "Password123!"
	sess, err := svc.SignUp(ctx, "Ada", email, pass)
	if err != nil {
		t.Fatal(err)
	}
	enr, err := svc.EnrollMFA(ctx, sess.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ConfirmMFA(ctx, sess.Human.ID, "", codeAt(t, enr.Secret, *f.clock)); err != nil {
		t.Fatal(err)
	}

	// Missing two-step code must be refused.
	if _, err := svc.RequestAccountDeletion(ctx, sess.Human.ID, email, pass, ""); !errors.Is(err, ErrMFACodeInvalid) {
		t.Fatalf("missing mfa code: got %v want ErrMFACodeInvalid", err)
	}
	// Wrong two-step code must be refused.
	bad := "000000"
	if codeAt(t, enr.Secret, *f.clock) == bad {
		bad = "111111"
	}
	if _, err := svc.RequestAccountDeletion(ctx, sess.Human.ID, email, pass, bad); !errors.Is(err, ErrMFACodeInvalid) {
		t.Fatalf("wrong mfa code: got %v want ErrMFACodeInvalid", err)
	}
	// Valid TOTP code succeeds (advance 30s so it's a fresh step after ConfirmMFA).
	f.advance(31 * 1e9)
	res, err := svc.RequestAccountDeletion(ctx, sess.Human.ID, email, pass, codeAt(t, enr.Secret, *f.clock))
	if err != nil {
		t.Fatalf("valid mfa delete: %v", err)
	}
	if res.PurgeAfter.IsZero() {
		t.Fatal("expected non-zero PurgeAfter")
	}

	// Also verify backup code works on a second MFA-enabled account.
	sess2, err := svc.SignUp(ctx, "Grace", "mfa-backup-del@example.com", pass)
	if err != nil {
		t.Fatal(err)
	}
	enr2, err := svc.EnrollMFA(ctx, sess2.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ConfirmMFA(ctx, sess2.Human.ID, "", codeAt(t, enr2.Secret, *f.clock)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestAccountDeletion(ctx, sess2.Human.ID, "mfa-backup-del@example.com", pass, enr2.BackupCodes[0]); err != nil {
		t.Fatalf("backup code delete: %v", err)
	}
}
