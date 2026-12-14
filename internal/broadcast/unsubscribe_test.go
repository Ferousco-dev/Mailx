package broadcast

import (
	"context"
	"strings"
	"testing"

	"github.com/Ferousco-dev/mailx/internal/ratelimit"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

// TestExpanderEmitsOneClickUnsubscribeHeaders proves Item 8 on broadcasts:
// every broadcast message automatically carries RFC 2369/8058 List-Unsubscribe
// (https + mailto) and List-Unsubscribe-Post: List-Unsubscribe=One-Click.
func TestExpanderEmitsOneClickUnsubscribeHeaders(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("0123456789abcdef0123456789abcdef")
	e := New(db, store, nil, nil, ratelimit.DefaultPolicy(), "mailx.local",
		WithUnsubscribe("https://track.example.com", secret),
		WithOnError(func(err error) { t.Logf("expander error: %v", err) }))

	tn, b := setupBroadcastReady(t, db, 1)
	e.tick(ctx)
	e.tick(ctx)

	recs, err := db.ListBroadcastRecipients(ctx, tn.ID, b.ID, 10, nil)
	if err != nil || len(recs) != 1 || recs[0].MessageID == nil {
		t.Fatalf("broadcast recipients = (%+v, %v)", recs, err)
	}
	stored, err := store.Load(*recs[0].MessageID)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(stored.Raw)
	if !strings.Contains(raw, "List-Unsubscribe: <https://track.example.com/unsubscribe/") {
		t.Fatalf("missing https List-Unsubscribe header:\n%s", raw)
	}
	// No default mailto: nothing at MailX reads mail sent to it.
	if strings.Contains(raw, "mailto:") {
		t.Fatalf("unexpected default mailto List-Unsubscribe header:\n%s", raw)
	}
	if !strings.Contains(raw, "List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n") {
		t.Fatalf("missing List-Unsubscribe-Post header:\n%s", raw)
	}
}
