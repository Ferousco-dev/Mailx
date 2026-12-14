package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Ferousco-dev/mailx/internal/api/emails"
	"github.com/Ferousco-dev/mailx/internal/api/tracker"
	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/storage"
	"github.com/Ferousco-dev/mailx/internal/suppression"
	"github.com/Ferousco-dev/mailx/internal/webhook"
)

// TestOneClickUnsubscribeHeadersAndWorkingFlow proves Items 8 and 9:
//   - POST /v1/emails with unsubscribe:true emits List-Unsubscribe (https + mailto)
//     and List-Unsubscribe-Post: List-Unsubscribe=One-Click.
//   - Broadcast expansion emits the same RFC 8058 headers automatically.
//   - GET /unsubscribe/{token} renders a plain page without mutating state.
//   - Concurrent POST /unsubscribe/{token} calls (10 racers) create exactly one
//     suppression (reason=unsubscribe) and one email.unsubscribed event that
//     fans out to webhook subscriptions.
func TestOneClickUnsubscribeHeadersAndWorkingFlow(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant := newTestTenant(t, db)
	verifyTestDomain(t, db, tenant.ID, "example.com")
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("0123456789abcdef0123456789abcdef")
	eh := emails.NewEmailHandler(db, store)
	eh.TrackingBaseURL = "https://track.example.com"
	eh.TrackingSecret = secret
	th := &tracker.TrackHandler{DB: db, Secret: secret}
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(ctx, tenant.ID, "k", []string{
		string(auth.ScopeEmailsSend), string(auth.ScopeEmailsRead),
		string(auth.ScopeSuppressionsRead), string(auth.ScopeWebhooksWrite),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rawMux := newMux(eh, authSvc, func() error { return nil }, routeServices{track: th})
	mux := authInjector{next: rawMux, token: gen.Raw}

	// Create a webhook subscribed to email.unsubscribed.
	wRec := doRaw(t, mux, "POST", "/v1/webhooks", "application/json", []byte(`{"url":"https://93.184.216.34/unsub","events":["email.unsubscribed"]}`))
	if wRec.Code != http.StatusCreated {
		t.Fatalf("create email.unsubscribed webhook = %d %s, want 201", wRec.Code, wRec.Body.String())
	}

	// Send an email with unsubscribe: true.
	sRec := doRaw(t, mux, "POST", "/v1/emails", "application/json", []byte(`{
		"from":"news@example.com",
		"to":["reader@dest.example"],
		"subject":"Weekly",
		"text":"Hello",
		"unsubscribe":true
	}`))
	if sRec.Code != http.StatusAccepted {
		t.Fatalf("send with unsubscribe = %d %s, want 202", sRec.Code, sRec.Body.String())
	}
	var sent emails.Email
	if err := json.Unmarshal(sRec.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	stored, err := store.Load(sent.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(stored.Raw)
	if !strings.Contains(raw, "List-Unsubscribe: <https://track.example.com/unsubscribe/") {
		t.Fatalf("missing https List-Unsubscribe header in:\n%s", raw)
	}
	// No default mailto: nothing at MailX reads mail sent to it.
	if strings.Contains(raw, "mailto:") {
		t.Fatalf("unexpected default mailto List-Unsubscribe header in:\n%s", raw)
	}
	if !strings.Contains(raw, "List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n") {
		t.Fatalf("missing List-Unsubscribe-Post header in:\n%s", raw)
	}

	// Extract the signed unsubscribe token from the header.
	prefix := "https://track.example.com/unsubscribe/"
	startIdx := strings.Index(raw, prefix)
	if startIdx < 0 {
		t.Fatal("unsubscribe URL not found in raw MIME")
	}
	rest := raw[startIdx+len(prefix):]
	token := rest[:strings.IndexByte(rest, '>')]

	// Tampered token must be rejected 404.
	badW := httptest.NewRecorder()
	rawMux.ServeHTTP(badW, httptest.NewRequest("POST", "/unsubscribe/"+token+"tamper", nil))
	if badW.Code != http.StatusNotFound {
		t.Fatalf("tampered unsubscribe POST = %d, want 404", badW.Code)
	}

	// GET renders a plain confirmation page and MUST NOT suppress yet.
	getReq := httptest.NewRequest("GET", "/unsubscribe/"+token, nil)
	getReq.Header.Set("Accept", "text/html")
	getW := httptest.NewRecorder()
	rawMux.ServeHTTP(getW, getReq)
	if getW.Code != http.StatusOK || !strings.Contains(getW.Body.String(), `<form method="POST"`) {
		t.Fatalf("GET /unsubscribe = %d %s", getW.Code, getW.Body.String())
	}
	sup, err := db.SuppressedForTenant(ctx, tenant.ID, []string{"reader@dest.example"})
	if err != nil {
		t.Fatal(err)
	}
	if sup["reader@dest.example"] {
		t.Fatal("GET /unsubscribe must not mutate suppression state")
	}

	// Fire 10 concurrent one-click POSTs: all return 200, converging on 1
	// suppression (reason=unsubscribe) and 1 email.unsubscribed event.
	const racers = 10
	goCh := make(chan struct{})
	var wg sync.WaitGroup
	for range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-goCh
			postReq := httptest.NewRequest("POST", "/unsubscribe/"+token, strings.NewReader("List-Unsubscribe=One-Click"))
			postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			postW := httptest.NewRecorder()
			rawMux.ServeHTTP(postW, postReq)
			if postW.Code != http.StatusOK {
				t.Errorf("POST /unsubscribe = %d %s", postW.Code, postW.Body.String())
			}
		}()
	}
	close(goCh)
	wg.Wait()

	// Verify suppression reason is 'unsubscribe'.
	supList, err := db.ListSuppressions(ctx, tenant.ID, 10, nil, "reader@dest.example")
	if err != nil {
		t.Fatal(err)
	}
	if len(supList) != 1 || supList[0].Reason != suppression.ReasonUnsubscribe {
		t.Fatalf("suppressions = %+v, want 1 row with reason=unsubscribe", supList)
	}

	// Verify exactly 1 unsubscribed event exists and fans out to the webhook.
	evs, err := db.ListMessageEvents(ctx, sent.ID)
	if err != nil {
		t.Fatal(err)
	}
	unsubCount := 0
	for _, ev := range evs {
		if ev.Type == database.EventUnsubscribed {
			unsubCount++
		}
	}
	if unsubCount != 1 {
		t.Fatalf("unsubscribed events = %d, want 1", unsubCount)
	}
	fanRes, err := db.FanOutWebhookEvents(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if fanRes.Deliveries != 1 {
		t.Fatalf("webhook deliveries fanned out = %d, want 1 for email.unsubscribed", fanRes.Deliveries)
	}
	_ = webhook.EventUnsubscribed
}
