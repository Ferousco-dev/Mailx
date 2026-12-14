package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"
)

// newTopUpFixture: the renewal fixture's owner and org, then a real $10
// pay-as-you-go top-up through the signed webhook (10,000 emails, card saved).
func newTopUpFixture(t *testing.T, withBox bool) *renewalFixture {
	t.Helper()
	f := newRenewalFixture(t, withBox)
	raw := []byte(`{"event":"charge.success","data":{"reference":"ref_topup_1","status":"success","amount":1000,"currency":"USD",
		"metadata":{"tenant_id":"` + f.orgID + `","plan":"payg"},"customer":{"customer_code":"CUS_1","email":"ada@example.com"},
		"authorization":{"authorization_code":"` + testAuthCode + `","reusable":true}}}`)
	if rec := f.webhook(t, raw); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "applied") {
		t.Fatalf("top-up webhook: %d %s", rec.Code, rec.Body)
	}
	if c := f.credits(t); c != 10_000 {
		t.Fatalf("credits after $10 = %d", c)
	}
	return f
}

func (f *renewalFixture) credits(t *testing.T) int64 {
	t.Helper()
	tp, err := f.db.GetTenantPlan(context.Background(), f.orgID)
	if err != nil {
		t.Fatal(err)
	}
	return tp.CreditEmails
}

func (f *renewalFixture) patchTopUp(t *testing.T, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("PATCH", "/v1/billing/auto-topup", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

func (f *renewalFixture) subscription(t *testing.T) subscriptions.SubscriptionResponse {
	t.Helper()
	req := httptest.NewRequest("GET", "/v1/billing/subscription?tenant_id="+f.orgID, nil)
	req.Header.Set("Authorization", "Bearer "+f.owner.AccessToken)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	var s subscriptions.SubscriptionResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
		t.Fatalf("subscription: %d %s", rec.Code, rec.Body)
	}
	return s
}

// Below $15 (the $10 balance is already below it), add $20, cap $100.
func (f *renewalFixture) enableTopUp(t *testing.T) {
	t.Helper()
	rec := f.patchTopUp(t, f.owner.AccessToken, `{"tenant_id":"`+f.orgID+`","enabled":true,"below_cents":1500,"amount_cents":2000,"monthly_cap_cents":10000}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body)
	}
}

func TestAutoTopUpOffByDefaultOwnerOnlyAndSettingNeverCharges(t *testing.T) {
	f := newTopUpFixture(t, true)
	ctx := context.Background()
	s := f.subscription(t)
	if s.AutoTopUp.Enabled || !s.AutoTopUp.Available || !s.CardOnFile {
		t.Fatalf("default: %+v card=%v", s.AutoTopUp, s.CardOnFile)
	}
	f.renewer.RunAutoTopUps(ctx, time.Now())
	if f.fc.count() != 0 {
		t.Fatal("charged while off (the default)")
	}

	on := `{"tenant_id":"` + f.orgID + `","enabled":true,"below_cents":1500,"amount_cents":2000,"monthly_cap_cents":10000}`
	if rec := f.patchTopUp(t, "", on); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", rec.Code)
	}
	other, err := f.svc.SignUp(ctx, "Eve", "eve@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.patchTopUp(t, other.AccessToken, on); rec.Code != http.StatusForbidden {
		t.Fatalf("non-owner: %d %s", rec.Code, rec.Body)
	}
	for _, bad := range []string{
		`{"tenant_id":"` + f.orgID + `","below_cents":1500,"amount_cents":2000,"monthly_cap_cents":10000}`,                               // no enabled
		`{"tenant_id":"` + f.orgID + `","enabled":true,"below_cents":2500,"amount_cents":2000,"monthly_cap_cents":10000}`,                // trigger above amount
		`{"tenant_id":"` + f.orgID + `","enabled":true,"below_cents":1500,"amount_cents":2000,"monthly_cap_cents":10000,"charge_now":1}`, // unknown field
	} {
		if rec := f.patchTopUp(t, f.owner.AccessToken, bad); rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("accepted %s: %d", bad, rec.Code)
		}
	}
	f.enableTopUp(t)
	if f.fc.count() != 0 {
		t.Fatal("turning it on charged the card; only the background pass may")
	}

	// A server without MAILX_BILLING_MASTER_KEY can't save cards, so it can't be turned on.
	g := newTopUpFixture(t, false)
	if g.subscription(t).AutoTopUp.Available {
		t.Fatal("available without a key box")
	}
	rec := g.patchTopUp(t, g.owner.AccessToken, `{"tenant_id":"`+g.orgID+`","enabled":true,"below_cents":1500,"amount_cents":2000,"monthly_cap_cents":10000}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no box: %d %s", rec.Code, rec.Body)
	}
}

func TestAutoTopUpChargesOnceAddsCreditsAndEmails(t *testing.T) {
	f := newTopUpFixture(t, true)
	f.enableTopUp(t)
	ctx := context.Background()
	now := time.Now()
	f.renewer.RunAutoTopUps(ctx, now)
	if f.fc.count() != 1 {
		t.Fatalf("charges = %d", f.fc.count())
	}
	ch := f.fc.charges[0]
	if ch["amount"].(float64) != 2000 || ch["authorization_code"] != testAuthCode {
		t.Fatalf("charge body: %v", ch)
	}
	if c := f.credits(t); c != 30_000 {
		t.Fatalf("credits = %d, want 30000", c)
	}
	if n := len(f.mailer.matching("topped up")); n != 1 {
		t.Fatalf("emails = %d", n)
	}
	// Balance is above the trigger now: no more charges.
	f.renewer.RunAutoTopUps(ctx, now.Add(5*time.Minute))
	if f.fc.count() != 1 {
		t.Fatal("charged again with a healthy balance")
	}
	// Paystack's own webhook for the same charge adds nothing.
	ref := ch["reference"].(string)
	raw := []byte(`{"event":"charge.success","data":{"reference":"` + ref + `","status":"success","amount":2000,"currency":"USD",
		"metadata":{"tenant_id":"` + f.orgID + `","plan":"payg"},"customer":{"email":"ada@example.com"}}}`)
	if rec := f.webhook(t, raw); !strings.Contains(rec.Body.String(), "already_applied") {
		t.Fatalf("webhook for the same charge: %s", rec.Body)
	}
	if c := f.credits(t); c != 30_000 {
		t.Fatalf("credits after webhook replay = %d", c)
	}
	if s := f.subscription(t); s.AutoTopUp.SpentCents != 2000 {
		t.Fatalf("spent = %d", s.AutoTopUp.SpentCents)
	}
}

func TestAutoTopUpDeclineTurnsItOffAndEmails(t *testing.T) {
	f := newTopUpFixture(t, true)
	f.fc.mode = "decline"
	f.enableTopUp(t)
	ctx := context.Background()
	f.renewer.RunAutoTopUps(ctx, time.Now())
	f.renewer.RunAutoTopUps(ctx, time.Now().Add(time.Hour))
	if f.fc.count() != 1 {
		t.Fatalf("a declined card was charged %d times", f.fc.count())
	}
	if f.subscription(t).AutoTopUp.Enabled {
		t.Fatal("still on after a decline")
	}
	m := f.mailer.matching("failed and is now off")
	if len(m) != 1 || !strings.Contains(m[0].body, "Insufficient Funds") {
		t.Fatalf("failure email: %+v", m)
	}
	if c := f.credits(t); c != 10_000 {
		t.Fatalf("credits changed on decline: %d", c)
	}
}

// Paystack took the money but answered 502: never charge again blind.
// Verify later, then credit exactly once.
func TestAutoTopUpUnknownOutcomeReconciledNeverRecharged(t *testing.T) {
	f := newTopUpFixture(t, true)
	f.fc.mode = "error500"
	f.enableTopUp(t)
	ctx := context.Background()
	now := time.Now()
	f.renewer.RunAutoTopUps(ctx, now)
	f.renewer.RunAutoTopUps(ctx, now.Add(30*time.Minute)) // too fresh to verify; pending blocks
	if f.fc.count() != 1 || f.credits(t) != 10_000 {
		t.Fatalf("after ambiguous charge: charges=%d credits=%d", f.fc.count(), f.credits(t))
	}
	f.renewer.RunAutoTopUps(ctx, now.Add(2*time.Hour)) // verify -> success -> credit once
	if f.fc.count() != 1 {
		t.Fatalf("ambiguous charge was retried: %d", f.fc.count())
	}
	if c := f.credits(t); c != 30_000 {
		t.Fatalf("credits after reconcile = %d", c)
	}
	f.renewer.RunAutoTopUps(ctx, now.Add(3*time.Hour))
	if f.fc.count() != 1 || f.credits(t) != 30_000 {
		t.Fatal("reconciled top-up applied twice or re-charged")
	}
}

// Several servers' passes firing at once: one charge, one credit, one email.
func TestAutoTopUpConcurrentPassesChargeOnce(t *testing.T) {
	f := newTopUpFixture(t, true)
	f.enableTopUp(t)
	f.fc.delay = 30 * time.Millisecond
	ctx := context.Background()
	now := time.Now()
	const racers = 12
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			subscriptions.NewRenewer(f.db, f.cfg, f.mailer, nil).RunAutoTopUps(ctx, now.Add(time.Duration(i)*time.Microsecond))
		}(i)
	}
	close(start)
	wg.Wait()
	if f.fc.count() != 1 {
		t.Fatalf("charges = %d, want exactly 1", f.fc.count())
	}
	if c := f.credits(t); c != 30_000 {
		t.Fatalf("credits = %d, want 30000", c)
	}
	if n := len(f.mailer.matching("topped up")); n != 1 {
		t.Fatalf("emails = %d", n)
	}
}
