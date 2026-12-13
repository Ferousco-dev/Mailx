package webhook

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/database"
)

// TestWorkerPoolShutdownDoesNotCommitCancelledInFlightFailure proves M7:
// when SIGTERM cancels an in-flight webhook delivery, WorkerPool.safeDeliver
// does NOT commit a failed attempt via context.Background() (so Attempt 8 is
// never permanently dropped during a deploy; the durable lease expires and
// another worker retries it).
func TestWorkerPoolShutdownDoesNotCommitCancelledInFlightFailure(t *testing.T) {
	db := webhookTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "m7-shutdown")
	if err != nil {
		t.Fatal(err)
	}

	reqStarted := make(chan struct{})
	releaseSrv := make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-reqStarted:
		default:
			close(reqStarted)
		}
		select {
		case <-releaseSrv:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(releaseSrv)
		endpoint.Close()
	}()

	box, err := NewSecretBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	policy := URLPolicy{AllowHTTP: true, AllowPrivate: true}
	svc, err := NewService(db, box, policy)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := svc.Create(ctx, tenant.ID, endpoint.URL, []string{EventQueued})
	if err != nil {
		t.Fatal(err)
	}
	msgIDBytes := make([]byte, 16)
	_, _ = rand.Read(msgIDBytes)
	if _, err := db.InsertMessage(ctx, database.NewMessage{
		ID: hex.EncodeToString(msgIDBytes), TenantID: tenant.ID, MailFrom: "sender@example.com",
		Recipients: []database.RecipientInput{{Address: "recipient@example.com"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FanOutWebhookEvents(ctx, 10); err != nil {
		t.Fatal(err)
	}

	pool, err := NewWorkerPool(db, box, NewClient(policy), WorkerConfig{
		Workers:      1,
		PollInterval: 10 * time.Millisecond,
		ClaimLease:   time.Minute,
	}, func(err error) { t.Logf("webhook worker err: %v", err) })
	if err != nil {
		t.Fatal(err)
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	poolDone := make(chan error, 1)
	go func() {
		poolDone <- pool.Run(runCtx)
	}()

	// Wait until the webhook HTTP request is genuinely in-flight, then trigger shutdown.
	select {
	case <-reqStarted:
	case <-time.After(5 * time.Second):
		cancelRun()
		t.Fatal("webhook worker never started HTTP delivery")
	}
	cancelRun()
	select {
	case <-poolDone:
	case <-time.After(5 * time.Second):
		t.Fatal("webhook worker pool did not exit on shutdown")
	}

	// Delivery MUST still be 'delivering' (uncommitted, lease reclaimable),
	// NOT 'retrying' or 'failed'.
	deliveries, err := db.ListWebhookDeliveries(ctx, tenant.ID, sub.Subscription.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(deliveries) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(deliveries))
	}
	if deliveries[0].Status != "delivering" {
		t.Fatalf("delivery status after shutdown cancel = %q, want \"delivering\" (must not commit failure on shutdown)", deliveries[0].Status)
	}
}
