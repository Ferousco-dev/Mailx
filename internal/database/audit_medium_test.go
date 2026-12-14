package database

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/feedback"
)

// TestAttemptMFAChallengeSerializesConcurrentChecks proves M4 deterministically:
// when only 1 attempt remains on an MFA challenge, a concurrent AttemptMFAChallenge
// blocks on SELECT ... FOR UPDATE instead of entering checkFn simultaneously
// (eliminating the TOCTOU bypass of maxAttempts).
func TestAttemptMFAChallengeSerializesConcurrentChecks(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	h, err := db.CreateHuman(ctx, "Ada", "ada-m4@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := db.CreateMFAChallenge(ctx, h.ID, "tok-hash-m4", now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}

	entered1 := make(chan struct{})
	release1 := make(chan struct{})
	var checks atomic.Int32
	var wg sync.WaitGroup
	wg.Add(2)

	// Racer 1 holds the challenge inside checkFn on the final allowed attempt (maxAttempts=1).
	go func() {
		defer wg.Done()
		_, _ = db.AttemptMFAChallenge(ctx, "tok-hash-m4", 1, now, func(MFAChallenge, MFASecrets) (*int64, string, error) {
			checks.Add(1)
			close(entered1)
			<-release1
			return nil, "", ErrMFAConsumed
		})
	}()
	<-entered1

	// Racer 2 starts while Racer 1 is inside checkFn. With FOR UPDATE, Racer 2
	// waits on the PostgreSQL row lock (wait_event_type='Lock') and once Racer 1
	// commits failure #1, Racer 2 observes used_at != NULL and never enters checkFn.
	go func() {
		defer wg.Done()
		_, _ = db.AttemptMFAChallenge(ctx, "tok-hash-m4", 1, now, func(MFAChallenge, MFASecrets) (*int64, string, error) {
			checks.Add(1)
			return nil, "", ErrMFAConsumed
		})
	}()

	waitDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDeadline) {
		if checks.Load() > 1 {
			break // TOCTOU happened!
		}
		var waiting int
		_ = db.pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database()
			  AND pid <> pg_backend_pid()
			  AND wait_event_type = 'Lock'`).Scan(&waiting)
		if waiting > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(release1)
	wg.Wait()

	if got := checks.Load(); got != 1 {
		t.Fatalf("concurrent checkFn invocations = %d, want 1 (TOCTOU bypass)", got)
	}
	c, err := db.GetMFAChallengeByHash(ctx, "tok-hash-m4")
	if err != nil {
		t.Fatal(err)
	}
	if c.FailedAttempts != 1 {
		t.Fatalf("failed_attempts = %d, want 1", c.FailedAttempts)
	}
}

// TestProcessFeedbackHardBounceAfterNonQualifyingBounceStillSuppresses proves M11.
func TestProcessFeedbackHardBounceAfterNonQualifyingBounceStillSuppresses(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "m11-feedback")
	if err != nil {
		t.Fatal(err)
	}
	msgID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertMessage(ctx, NewMessage{
		ID: msgID, TenantID: tenant.ID, MailFrom: "<from@example.com>", MessageIDHeader: "<m11@example.com>",
		Recipients: []RecipientInput{{Address: "<user@dest.example>"}},
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	// 1) Non-qualifying 5.7.1 permanent bounce transitions feedback_status to 'bounced' without suppressing.
	if _, err := db.ProcessFeedback(ctx, msgID, feedback.Feedback{
		Kind: feedback.KindBouncePermanent, Source: feedback.SourceDSN, FinalRecipient: "user@dest.example",
		EnhancedStatus: "5.7.1", ReceivedAt: now, RawSHA256: [32]byte{1},
	}); err != nil {
		t.Fatal(err)
	}
	sup, err := db.SuppressedForTenant(ctx, tenant.ID, []string{"user@dest.example"})
	if err != nil {
		t.Fatal(err)
	}
	if sup["user@dest.example"] {
		t.Fatal("5.7.1 policy bounce must not suppress recipient")
	}

	// 2) Subsequent 5.1.1 hard bounce for the same recipient MUST still suppress.
	if _, err := db.ProcessFeedback(ctx, msgID, feedback.Feedback{
		Kind: feedback.KindBouncePermanent, Source: feedback.SourceDSN, FinalRecipient: "user@dest.example",
		EnhancedStatus: "5.1.1", ReceivedAt: now.Add(time.Second), RawSHA256: [32]byte{2},
	}); err != nil {
		t.Fatal(err)
	}
	sup, err = db.SuppressedForTenant(ctx, tenant.ID, []string{"user@dest.example"})
	if err != nil {
		t.Fatal(err)
	}
	if !sup["user@dest.example"] {
		t.Fatal("5.1.1 hard bounce after prior 5.7.1 bounce skipped suppression (Audit M11)")
	}
}

// TestPurgeFKIndexesExistAndRollbackCleanly proves M14.
func TestPurgeFKIndexesExistAndRollbackCleanly(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	for _, idx := range []string{
		"idx_webhook_deliveries_tenant_event",
		"idx_suppressions_message_id",
		"idx_feedback_recipient_id",
	} {
		var exists bool
		if err := db.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = $1)`, idx).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Fatalf("missing purge FK index %s", idx)
		}
	}
	if err := db.MigrateDownOne(ctx); err != nil {
		t.Fatalf("MigrateDownOne(000042): %v", err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("re-Migrate(000042): %v", err)
	}
}
