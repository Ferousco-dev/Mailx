package broadcast

import (
	"context"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/ratelimit"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

// TestExpanderReleasesUnprocessedClaimedRecipientsOnEarlyExit proves H18:
// when a batch of claimed broadcast recipients exits early on rate-limit
// backpressure, the remaining unprocessed recipients have claimed_at cleared
// immediately so they can be claimed on the very next tick instead of stalling
// for the 5-minute claim lease.
func TestExpanderReleasesUnprocessedClaimedRecipientsOnEarlyExit(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Limit tenant queued messages to 2 so out of 5 claimed recipients, 2
	// materialize and the 3rd triggers backpressure ("tenant_queue_full").
	pol := ratelimit.DefaultPolicy()
	pol.TenantMaxQueuedMessages = 2
	e := New(db, store, nil, nil, pol, "mailx.local",
		WithOnError(func(err error) { t.Logf("expander error: %v", err) }))

	_, b := setupBroadcastReady(t, db, 5)
	// First tick: marks expanding, snapshots all 5, claims 5, materializes 2,
	// hits tenant_queue_full on the 3rd, and MUST release the remaining 3.
	e.tick(ctx)

	// Immediately try to claim remaining pending recipients: without H18's
	// ReleaseBroadcastRecipients, all 3 would remain leased for 5 minutes and
	// ClaimPendingBroadcastRecipients would return 0.
	reclaimed, err := db.ClaimPendingBroadcastRecipients(ctx, b.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(reclaimed) != 3 {
		t.Fatalf("immediately reclaimable pending recipients = %d, want 3 (unprocessed rows stayed leased)", len(reclaimed))
	}
	// Clean up our claim and raise the cap so the broadcast can finish normally.
	ids := make([]string, len(reclaimed))
	for i, r := range reclaimed {
		ids[i] = r.ID
	}
	if err := db.ReleaseBroadcastRecipients(ctx, ids); err != nil {
		t.Fatal(err)
	}
	e.policy.TenantMaxQueuedMessages = 100
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		e.tick(ctx)
		cur, err := db.GetBroadcast(ctx, b.TenantID, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		if cur.Status == "completed" {
			return
		}
	}
	t.Fatal("broadcast did not complete after lifting queue cap")
}
