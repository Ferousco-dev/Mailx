package database

import (
	"context"
	"errors"
	"testing"
)

// TestDisableMFARequiresTheVerifiedSecretToStillBeActive: a TOTP code checked
// against an old secret must not clear a secret enrolled since it was read.
func TestDisableMFARequiresTheVerifiedSecretToStillBeActive(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	h, err := db.CreateHuman(ctx, "Ada", "ada-mfa-secret@example.com", "$2a$10$hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE humans SET mfa_enabled = true, mfa_secret_ciphertext = '\x0102'::bytea,
		mfa_secret_nonce = '\x03'::bytea, mfa_last_used_step = 10 WHERE id = $1`, h.ID); err != nil {
		t.Fatal(err)
	}
	step := int64(20)
	if err := db.DisableMFA(ctx, h.ID, &step, []byte{0x09, 0x09}, ""); !errors.Is(err, ErrMFAConsumed) {
		t.Fatalf("code for a replaced secret cleared MFA: err=%v", err)
	}
	var enabled bool
	if err := db.pool.QueryRow(ctx, `SELECT mfa_enabled FROM humans WHERE id = $1`, h.ID).Scan(&enabled); err != nil || !enabled {
		t.Fatalf("MFA should still be on: enabled=%v err=%v", enabled, err)
	}
	if err := db.DisableMFA(ctx, h.ID, &step, []byte{0x01, 0x02}, ""); err != nil {
		t.Fatalf("code for the active secret should disable MFA: %v", err)
	}
}
