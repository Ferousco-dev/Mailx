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

		var wg sync.WaitGroup
		stop := make(chan struct{})
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
						comp, err := db.TryCompleteBroadcast(ctx, br.ID)
						if err != nil {
							t.Errorf("TryCompleteBroadcast err: %v", err)
							return
						}
						if comp {
							t.Errorf("round %d: broadcast prematurely completed while a pending recipient was committed by final snapshot", round)
							return
						}
					}
				}
			}()
		}
		time.Sleep(5 * time.Millisecond)
		if err := snapTx.Commit(ctx); err != nil {
			close(stop)
			wg.Wait()
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
		close(stop)
		wg.Wait()
		if t.Failed() {
			return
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
	aud, err := db.CreateAudience(ctx, NewAudience{TenantID: tenant.ID, Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddAudienceMember(ctx, tenant.ID, aud.ID, c.ID); err != nil {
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
	if exp.Contact == nil || len(exp.Recipients) != 1 || len(exp.BroadcastSnapshots) != 1 {
		t.Fatalf("case-insensitive GDPR export missed data: %+v", exp)
	}

	del, err := db.DeleteSubjectData(ctx, tenant.ID, "alice.mixed@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !del.ContactDeleted || del.RecipientsDeleted != 1 || del.BroadcastRecipientsDeleted != 1 {
		t.Fatalf("case-insensitive GDPR delete missed rows: %+v", del)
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

	// Race DisableWebhookSubscription against CompleteWebhookAttempt: zero deadlocks.
	var wg sync.WaitGroup
	var disErr, compErr error
	start := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		disErr = db.DisableWebhookSubscription(ctx, tenant.ID, sub.ID)
	}()
	go func() {
		defer wg.Done()
		<-start
		compErr = db.CompleteWebhookAttempt(ctx, WebhookAttemptResult{
			DeliveryID:    claimed.ID,
			LeaseToken:    claimed.LeaseToken,
			AttemptNumber: claimed.AttemptCount,
			Status:        "succeeded",
			CompletedAt:   time.Now().UTC(),
		})
	}()
	close(start)
	wg.Wait()
	if disErr != nil {
		t.Fatalf("DisableWebhookSubscription error (possible deadlock): %v", disErr)
	}
	if compErr != nil && !errors.Is(compErr, ErrNotFound) {
		t.Fatalf("CompleteWebhookAttempt error (possible deadlock): %v", compErr)
	}
}

// TestConcurrentMigrateSerializedByAdvisoryLock proves H20.
func TestConcurrentMigrateSerializedByAdvisoryLock(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	// Roll back latest migration (000041) and race 6 concurrent Migrate() calls.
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
