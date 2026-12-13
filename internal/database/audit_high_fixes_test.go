package database

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// TestBroadcastTryCompleteSerializedAgainstFinalSnapshot proves H1: while a
// snapshot transaction inserts pending recipients and sets snapshot_complete=true,
// a concurrent TryCompleteBroadcast blocks on FOR UPDATE and observes the
// pending recipient instead of prematurely completing the broadcast.
func TestBroadcastTryCompleteSerializedAgainstFinalSnapshot(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "h1-broadcast")
	if err != nil {
		t.Fatal(err)
	}
	aud, err := db.CreateAudience(ctx, NewAudience{TenantID: tenant.ID, Name: "all"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBroadcast(ctx, NewBroadcast{
		TenantID: tenant.ID, AudienceID: aud.ID, Name: "b1", FromAddress: "news@example.com",
		SubjectTemplate: "hi", TextTemplate: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.MarkBroadcastExpanding(ctx, b.ID); err != nil {
		t.Fatal(err)
	}

	// Race final snapshot commit (inserting pending recipient + setting
	// snapshot_complete=true) against concurrent TryCompleteBroadcast callers.
	// Without locking broadcasts FOR UPDATE across the pending check + update,
	// TryCompleteBroadcast can observe pending=false before snapTx commits and
	// then run UPDATE broadcasts after snapTx commits, prematurely completing
	// the broadcast and dropping the pending recipient.
	for round := range 25 {
		br, err := db.CreateBroadcast(ctx, NewBroadcast{
			TenantID: tenant.ID, AudienceID: aud.ID, Name: fmt.Sprintf("b1-%d", round), FromAddress: "news@example.com",
			SubjectTemplate: "hi", TextTemplate: "hello",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.MarkBroadcastExpanding(ctx, br.ID); err != nil {
			t.Fatal(err)
		}
		snapTx, err := db.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := snapTx.Exec(ctx, `SELECT 1 FROM broadcasts WHERE id = $1 FOR UPDATE`, br.ID); err != nil {
			_ = snapTx.Rollback(ctx)
			t.Fatal(err)
		}
		rid, err := newID()
		if err != nil {
			_ = snapTx.Rollback(ctx)
			t.Fatal(err)
		}
		cid, err := newID()
		if err != nil {
			_ = snapTx.Rollback(ctx)
			t.Fatal(err)
		}
		if _, err := snapTx.Exec(ctx, `
			INSERT INTO broadcast_recipients (id, tenant_id, broadcast_id, contact_id, email, name, attributes)
			VALUES ($1, $2, $3, $4, 'u@example.com', 'U', '{}'::jsonb)`, rid, tenant.ID, br.ID, cid); err != nil {
			_ = snapTx.Rollback(ctx)
			t.Fatal(err)
		}
		if _, err := snapTx.Exec(ctx, `UPDATE broadcasts SET snapshot_complete = true WHERE id = $1`, br.ID); err != nil {
			_ = snapTx.Rollback(ctx)
			t.Fatal(err)
		}

		// Start TryCompleteBroadcast concurrently while snapTx holds the
		// broadcasts row lock FOR UPDATE. Wait on pg_stat_activity until the
		// goroutine is actively blocked on the lock (no fixed sleep), then
		// commit snapTx and verify TryCompleteBroadcast sees the pending row.
		done := make(chan struct{})
		var comp bool
		var compErr error
		go func() {
			defer close(done)
			comp, compErr = db.TryCompleteBroadcast(ctx, br.ID)
		}()

		waitDeadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(waitDeadline) {
			select {
			case <-done:
				// Finished without blocking on broadcasts lock (e.g. if FOR UPDATE was removed).
				goto afterWait
			default:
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
	afterWait:
		if err := snapTx.Commit(ctx); err != nil {
			<-done
			t.Fatal(err)
		}
		<-done
		if compErr != nil {
			t.Fatalf("round %d: TryCompleteBroadcast err: %v", round, compErr)
		}
		if comp {
			t.Fatalf("round %d: broadcast prematurely completed while a pending recipient was committed by final snapshot", round)
		}
		// Double-check after commit too.
		comp2, err := db.TryCompleteBroadcast(ctx, br.ID)
		if err != nil {
			t.Fatal(err)
		}
		if comp2 {
			t.Fatalf("round %d: broadcast completed despite pending recipient", round)
		}
	}
	_ = b
}

// TestReleaseBroadcastRecipientsClearsClaimImmediately proves H18.
func TestReleaseBroadcastRecipientsClearsClaimImmediately(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "h18-release")
	if err != nil {
		t.Fatal(err)
	}
	aud, err := db.CreateAudience(ctx, NewAudience{TenantID: tenant.ID, Name: "list"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		c, err := db.CreateContact(ctx, NewContact{TenantID: tenant.ID, Email: fmt.Sprintf("u%d@example.com", i)})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.AddAudienceMember(ctx, tenant.ID, aud.ID, c.ID); err != nil {
			t.Fatal(err)
		}
	}
	b, err := db.CreateBroadcast(ctx, NewBroadcast{
		TenantID: tenant.ID, AudienceID: aud.ID, Name: "b18", FromAddress: "news@example.com",
		SubjectTemplate: "hi", TextTemplate: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.MarkBroadcastExpanding(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.SnapshotBroadcastBatch(ctx, b, 10); err != nil {
		t.Fatal(err)
	}
	claimed, err := db.ClaimPendingBroadcastRecipients(ctx, b.ID, 4)
	if err != nil || len(claimed) != 4 {
		t.Fatalf("claimed = (%d, %v), want 4", len(claimed), err)
	}
	// Release 2 unprocessed rows -> immediately re-claimable on next call.
	if err := db.ReleaseBroadcastRecipients(ctx, []string{claimed[2].ID, claimed[3].ID}); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := db.ClaimPendingBroadcastRecipients(ctx, b.ID, 4)
	if err != nil || len(reclaimed) != 2 {
		t.Fatalf("reclaimed = (%d, %v), want 2", len(reclaimed), err)
	}
}

// TestGDPRCaseInsensitiveLocalPartExportAndDelete proves H17.
func TestGDPRCaseInsensitiveLocalPartExportAndDelete(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "h17-gdpr")
	if err != nil {
		t.Fatal(err)
	}

	c, err := db.CreateContact(ctx, NewContact{TenantID: tenant.ID, Email: "Alice.Mixed@example.com", Name: "Alice"})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := db.CreateContact(ctx, NewContact{TenantID: tenant.ID, Email: "ALICE.MIXED@example.com", Name: "Alice Upper"})
	if err != nil {
		t.Fatal(err)
	}
	aud, err := db.CreateAudience(ctx, NewAudience{TenantID: tenant.ID, Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	aud2, err := db.CreateAudience(ctx, NewAudience{TenantID: tenant.ID, Name: "a2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddAudienceMember(ctx, tenant.ID, aud.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.AddAudienceMember(ctx, tenant.ID, aud2.ID, c2.ID); err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBroadcast(ctx, NewBroadcast{
		TenantID: tenant.ID, AudienceID: aud.ID, Name: "b17", FromAddress: "news@example.com",
		SubjectTemplate: "hi", TextTemplate: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.MarkBroadcastExpanding(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.SnapshotBroadcastBatch(ctx, b, 10); err != nil {
		t.Fatal(err)
	}
	msgID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertMessage(ctx, NewMessage{
		ID: msgID, TenantID: tenant.ID, MailFrom: "<from@example.com>", MessageIDHeader: "<m@example.com>",
		Recipients: []RecipientInput{{Address: "<ALICE.MIXED@example.com>"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Query using all-lowercase local part must find mixed-case contact,
	// broadcast snapshot, and uppercase recipient.
	exp, err := db.ExportSubjectData(ctx, tenant.ID, "alice.mixed@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if exp.Contact == nil || len(exp.AudienceID) != 2 || len(exp.Recipients) != 1 || len(exp.BroadcastSnapshots) != 1 {
		t.Fatalf("case-insensitive GDPR export missed data: %+v", exp)
	}

	del, err := db.DeleteSubjectData(ctx, tenant.ID, "alice.mixed@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !del.ContactDeleted || del.RecipientsDeleted != 1 || del.BroadcastRecipientsDeleted != 1 {
		t.Fatalf("case-insensitive GDPR delete missed rows: %+v", del)
	}
	// Verify BOTH case-variant contacts were deleted.
	expAfter, err := db.ExportSubjectData(ctx, tenant.ID, "alice.mixed@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if expAfter.Contact != nil || len(expAfter.AudienceID) != 0 || len(expAfter.Recipients) != 0 || len(expAfter.BroadcastSnapshots) != 0 {
		t.Fatalf("data remained after GDPR delete: %+v", expAfter)
	}
}

// TestWebhookComplainedSubscriptionAndDisableLockOrder proves H2 and H12.
func TestWebhookComplainedSubscriptionAndDisableLockOrder(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "h2-h12-webhook")
	if err != nil {
		t.Fatal(err)
	}

	// H2: 'email.complained' must be accepted by webhook_subscriptions_event_types_check.
	sub, err := db.InsertWebhookSubscription(ctx, NewWebhookSubscription{
		TenantID:         tenant.ID,
		URL:              "https://hooks.example.com/complained",
		EventTypes:       []string{"email.complained", "email.bounced"},
		SecretCiphertext: []byte("ct"),
		SecretNonce:      []byte("nonce"),
	})
	if err != nil {
		t.Fatalf("InsertWebhookSubscription(email.complained) failed: %v", err)
	}

	// H12: DisableWebhookSubscription cancels delivering deliveries and closes
	// in-progress attempts without lock-order inversion.
	msgID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertMessage(ctx, NewMessage{
		ID: msgID, TenantID: tenant.ID, MailFrom: "<a@example.com>", MessageIDHeader: "<h12@example.com>",
		Recipients: []RecipientInput{{Address: "<b@example.com>"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendEvent(ctx, tenant.ID, msgID, EventComplained, map[string]any{"recipient": "b@example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FanOutWebhookEvents(ctx, 100); err != nil {
		t.Fatal(err)
	}
	claimed, err := db.ClaimWebhookDelivery(ctx, time.Now().UTC(), time.Minute)
	if err != nil {
		t.Fatalf("ClaimWebhookDelivery failed: %v", err)
	}

	// Verify H2 first on sub, then disable sub so the per-tenant active-claim
	// guard lets each round below claim cleanly.
	if err := db.DisableWebhookSubscription(ctx, tenant.ID, sub.ID); err != nil {
		t.Fatalf("initial DisableWebhookSubscription: %v", err)
	}

	// Race DisableWebhookSubscription against CompleteWebhookAttempt across 10
	// rounds to verify zero PostgreSQL 40P01 deadlocks under concurrency.
	for round := range 10 {
		s, err := db.InsertWebhookSubscription(ctx, NewWebhookSubscription{
			TenantID:         tenant.ID,
			URL:              fmt.Sprintf("https://hooks.example.com/complained-%d", round),
			EventTypes:       []string{"email.complained"},
			SecretCiphertext: []byte("ct"),
			SecretNonce:      []byte("nonce"),
		})
		if err != nil {
			t.Fatalf("round %d insert sub: %v", round, err)
		}
		if _, err := db.AppendEvent(ctx, tenant.ID, msgID, EventComplained, map[string]any{"recipient": "b@example.com", "round": round}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.FanOutWebhookEvents(ctx, 100); err != nil {
			t.Fatal(err)
		}
		cl, err := db.ClaimWebhookDelivery(ctx, time.Now().UTC(), time.Minute)
		if err != nil {
			t.Fatalf("round %d claim: %v", round, err)
		}
		var wg sync.WaitGroup
		var disErr, compErr error
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			disErr = db.DisableWebhookSubscription(ctx, tenant.ID, s.ID)
		}()
		go func() {
			defer wg.Done()
			<-start
			compErr = db.CompleteWebhookAttempt(ctx, WebhookAttemptResult{
				DeliveryID:    cl.ID,
				LeaseToken:    cl.LeaseToken,
				AttemptNumber: cl.AttemptCount,
				Status:        "succeeded",
				CompletedAt:   time.Now().UTC(),
			})
		}()
		close(start)
		wg.Wait()
		if disErr != nil {
			t.Fatalf("round %d DisableWebhookSubscription error (possible deadlock): %v", round, disErr)
		}
		if compErr != nil && !errors.Is(compErr, ErrNotFound) {
			t.Fatalf("round %d CompleteWebhookAttempt error (possible deadlock): %v", round, compErr)
		}
	}
	_ = claimed
}

// TestConcurrentMigrateSerializedByAdvisoryLock proves H20: Migrate acquires
// migrationAdvisoryLockKey before running DDL so simultaneous multi-node
// startups serialize cleanly instead of racing on DDL/schema_migrations_pkey.
func TestConcurrentMigrateSerializedByAdvisoryLock(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	// 1) Deterministic lock-enforcement proof: hold migrationAdvisoryLockKey on
	// a separate connection and verify Migrate() blocks on it rather than
	// proceeding unsynchronized.
	holder, err := db.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationAdvisoryLockKey); err != nil {
		t.Fatal(err)
	}
	lockedDone := make(chan error, 1)
	go func() {
		lockedDone <- db.Migrate(ctx)
	}()

	waitDeadline := time.Now().Add(3 * time.Second)
	sawLockWait := false
	for time.Now().Before(waitDeadline) {
		select {
		case err := <-lockedDone:
			_, _ = holder.Exec(ctx, `SELECT pg_advisory_unlock($1)`, migrationAdvisoryLockKey)
			t.Fatalf("Migrate() returned (%v) while migrationAdvisoryLockKey was held; not serialized", err)
		default:
		}
		var waiting int
		_ = db.pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database()
			  AND wait_event_type = 'Lock' AND wait_event = 'advisory'`).Scan(&waiting)
		if waiting > 0 {
			sawLockWait = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	_, _ = holder.Exec(ctx, `SELECT pg_advisory_unlock($1)`, migrationAdvisoryLockKey)
	if err := <-lockedDone; err != nil {
		t.Fatalf("Migrate() after advisory unlock failed: %v", err)
	}
	if !sawLockWait {
		t.Fatal("Migrate() did not wait on PostgreSQL advisory lock")
	}

	// 2) Roll back latest migration and race 6 concurrent Migrate() calls.
	if err := db.MigrateDownOne(ctx); err != nil {
		t.Fatalf("MigrateDownOne: %v", err)
	}
	const racers = 6
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, racers)
	for range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- db.Migrate(ctx)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Migrate() failed: %v", err)
		}
	}
}
