package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/emails"

	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/billing"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/humanauth"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

const testPaystackSecret = "sk_test_billing_secret"

type fakePaystack struct {
	mu   sync.Mutex
	reqs []map[string]any
}

func (f *fakePaystack) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/transaction/initialize" || r.Header.Get("Authorization") != "Bearer "+testPaystackSecret {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":false,"message":"bad"}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.reqs = append(f.reqs, body)
		f.mu.Unlock()
		_, _ = w.Write([]byte(`{"status":true,"message":"ok","data":{"authorization_url":"https://checkout.paystack.com/abc","reference":"ref_abc"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

type billingAPI struct {
	mux http.Handler
	db  *database.DB
	svc *humanauth.Service
	ps  *billing.Paystack
	fp  *fakePaystack
}

func newBillingAPI(t *testing.T) billingAPI {
	t.Helper()
	db := newTestDB(t)
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := humanauth.NewService(db, []byte("test-secret-at-least-32-bytes-long!!"))
	if err != nil {
		t.Fatal(err)
	}
	fp := &fakePaystack{}
	ps, err := billing.NewPaystack(testPaystackSecret, fp.server(t).URL)
	if err != nil {
		t.Fatal(err)
	}
	db.EnablePlanEnforcement()
	mux := newMux(emails.NewEmailHandler(db, store), auth.NewService(db, nil), func() error { return nil },
		routeServices{humanAuth: svc, billing: &subscriptions.BillingConfig{Paystack: ps}})
	return billingAPI{mux: mux, db: db, svc: svc, ps: ps, fp: fp}
}

func (b billingAPI) do(t *testing.T, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	b.mux.ServeHTTP(rec, req)
	return rec
}

func (b billingAPI) webhook(t *testing.T, raw []byte, sig string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/v1/billing/webhook", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if sig != "" {
		req.Header.Set("x-paystack-signature", sig)
	}
	rec := httptest.NewRecorder()
	b.mux.ServeHTTP(rec, req)
	return rec
}

func chargeSuccess(tenantID, plan, ref string, amount int64) []byte {
	b, _ := json.Marshal(map[string]any{
		"event": "charge.success",
		"data": map[string]any{
			"reference": ref, "status": "success", "amount": amount, "currency": "USD",
			"metadata": map[string]any{"tenant_id": tenantID, "plan": plan},
			"customer": map[string]any{"customer_code": "CUS_x"},
		},
	})
	return b
}

func TestBillingCheckoutOwnerOnly(t *testing.T) {
	b := newBillingAPI(t)
	ctx := context.Background()
	owner, err := b.svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	org, err := b.svc.CreateOrganization(ctx, owner.Human.ID, "Acme", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.svc.SignUp(ctx, "Eve", "eve@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}

	topUp := map[string]any{"tenant_id": org.ID, "amount_cents": 1000}
	if rec := b.do(t, "POST", "/v1/billing/checkout", "", topUp); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", rec.Code)
	}
	if rec := b.do(t, "POST", "/v1/billing/checkout", other.AccessToken, topUp); rec.Code != http.StatusForbidden {
		t.Fatalf("non-owner: %d %s", rec.Code, rec.Body)
	}
	rec := b.do(t, "POST", "/v1/billing/checkout", owner.AccessToken, topUp)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "https://checkout.paystack.com/abc") {
		t.Fatalf("owner checkout: %d %s", rec.Code, rec.Body)
	}
	if len(b.fp.reqs) != 1 {
		t.Fatalf("paystack calls = %d, want 1 (non-owner must never reach Paystack)", len(b.fp.reqs))
	}
	got := b.fp.reqs[0]
	meta, _ := got["metadata"].(map[string]any)
	if got["email"] != "ada@example.com" || got["currency"] != "USD" || got["amount"] != float64(1000) || meta["tenant_id"] != org.ID || meta["plan"] != "payg" {
		t.Fatalf("unexpected initialize body %+v", got)
	}
}

func TestBillingCheckoutRejectsInvalidRequestsBeforePaystack(t *testing.T) {
	b := newBillingAPI(t)
	owner, err := b.svc.SignUp(context.Background(), "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	org, err := b.svc.CreateOrganization(context.Background(), owner.Human.ID, "Acme", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body, contentType string
		wantStatus              int
		wantCode                string
	}{
		{"missing tenant", `{"amount_cents":1000}`, "application/json", http.StatusUnprocessableEntity, "invalid_tenant"},
		{"missing amount", `{"tenant_id":"` + org.ID + `"}`, "application/json", http.StatusUnprocessableEntity, "invalid_amount"},
		{"under $10", `{"tenant_id":"` + org.ID + `","amount_cents":999}`, "application/json", http.StatusUnprocessableEntity, "invalid_amount"},
		{"over $1,000", `{"tenant_id":"` + org.ID + `","amount_cents":100001}`, "application/json", http.StatusUnprocessableEntity, "invalid_amount"},
		{"malformed JSON", `{"tenant_id":`, "application/json", http.StatusBadRequest, "invalid_json"},
		{"wrong content type", `{"tenant_id":"` + org.ID + `","amount_cents":1000}`, "text/plain", http.StatusUnsupportedMediaType, "unsupported_media_type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/billing/checkout", strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer "+owner.AccessToken)
			req.Header.Set("Content-Type", tc.contentType)
			rec := httptest.NewRecorder()
			b.mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), `"code":"`+tc.wantCode+`"`) {
				t.Fatalf("status = %d, body = %s; want %d %s", rec.Code, rec.Body, tc.wantStatus, tc.wantCode)
			}
			b.fp.mu.Lock()
			calls := len(b.fp.reqs)
			b.fp.mu.Unlock()
			if calls != 0 {
				t.Fatalf("invalid checkout made %d Paystack calls", calls)
			}
		})
	}
}

// A top-up credits exactly what Paystack says was paid, once.
func TestBillingWebhookTopUp(t *testing.T) {
	b := newBillingAPI(t)
	ctx := context.Background()
	tn := newTestTenant(t, b.db)
	apply := func(body []byte) string {
		t.Helper()
		rec := b.webhook(t, body, b.ps.Sign(body))
		if rec.Code != http.StatusOK {
			t.Fatalf("webhook: %d %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	if got := apply(chargeSuccess(tn.ID, "payg", "top-small", 999)); !strings.Contains(got, "ignored") {
		t.Fatalf("under the minimum: %s", got)
	}
	body := chargeSuccess(tn.ID, "payg", "top-1", 2500)
	if got := apply(body); !strings.Contains(got, `"applied"`) {
		t.Fatalf("valid top-up: %s", got)
	}
	if got := apply(body); !strings.Contains(got, "already_applied") {
		t.Fatalf("replay: %s", got)
	}
	tp, _ := b.db.GetTenantPlan(ctx, tn.ID)
	if tp.Plan != "payg" || tp.CreditEmails != 25_000 {
		t.Fatalf("after $25 top-up and a replay: %+v", tp)
	}
}

func TestBillingWebhookSignatureAndReplay(t *testing.T) {
	b := newBillingAPI(t)
	ctx := context.Background()
	tn := newTestTenant(t, b.db)
	body := chargeSuccess(tn.ID, "pro", "ref-1", 2000)

	cases := []struct {
		name string
		sig  string
	}{
		{"missing", ""},
		{"not hex", "zzzz"},
		{"wrong key", mustSign(t, "sk_other", body)},
		{"signature of different body", b.ps.Sign(chargeSuccess(tn.ID, "pro", "ref-1", 9999))},
	}
	for _, c := range cases {
		if rec := b.webhook(t, body, c.sig); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: got %d, want 401", c.name, rec.Code)
		}
	}
	if tp, _ := b.db.GetTenantPlan(ctx, tn.ID); tp.Plan != "free" {
		t.Fatalf("unverified webhook changed the plan: %+v", tp)
	}

	if rec := b.webhook(t, body, b.ps.Sign(body)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "applied") {
		t.Fatalf("valid: %d %s", rec.Code, rec.Body)
	}
	tp, _ := b.db.GetTenantPlan(ctx, tn.ID)
	if tp.Plan != "pro" || tp.Status != "active" || tp.CurrentPeriodEnd == nil {
		t.Fatalf("plan not applied: %+v", tp)
	}
	firstEnd := *tp.CurrentPeriodEnd

	if rec := b.webhook(t, body, b.ps.Sign(body)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "already_applied") {
		t.Fatalf("replay: %d %s", rec.Code, rec.Body)
	}
	if tp, _ := b.db.GetTenantPlan(ctx, tn.ID); !tp.CurrentPeriodEnd.Equal(firstEnd) {
		t.Fatal("replay extended the period")
	}

	malformed := []byte(`{"event":`)
	if rec := b.webhook(t, malformed, b.ps.Sign(malformed)); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed signed body: %d", rec.Code)
	}
	// Signed but underpaid / wrong currency / unknown event: acknowledged, not applied.
	under := chargeSuccess(tn.ID, "pro", "ref-under", 600)
	if rec := b.webhook(t, under, b.ps.Sign(under)); rec.Code != http.StatusOK {
		t.Fatalf("underpaid: %d", rec.Code)
	}
	unknown := []byte(`{"event":"subscription.create","data":{}}`)
	if rec := b.webhook(t, unknown, b.ps.Sign(unknown)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ignored") {
		t.Fatalf("unknown event: %d %s", rec.Code, rec.Body)
	}
	if tp, _ := b.db.GetTenantPlan(ctx, tn.ID); tp.Plan != "pro" {
		t.Fatalf("underpaid pro charge changed plan: %+v", tp)
	}
}

func TestBillingWebhookRejectsUnusableSignedCharges(t *testing.T) {
	b := newBillingAPI(t)
	tn := newTestTenant(t, b.db)
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"missing reference", func(d map[string]any) { d["reference"] = "" }},
		{"missing tenant", func(d map[string]any) { d["metadata"].(map[string]any)["tenant_id"] = "" }},
		{"free plan", func(d map[string]any) { d["metadata"].(map[string]any)["plan"] = "free" }},
		{"unknown plan", func(d map[string]any) { d["metadata"].(map[string]any)["plan"] = "enterprise" }},
		{"failed charge", func(d map[string]any) { d["status"] = "failed" }},
		{"wrong currency", func(d map[string]any) { d["currency"] = "NGN" }},
		{"underpaid", func(d map[string]any) { d["amount"] = 599 }},
		{"unknown tenant", func(d map[string]any) { d["metadata"].(map[string]any)["tenant_id"] = "missing-tenant" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := map[string]any{
				"reference": "ref-" + tc.name, "status": "success", "amount": 2000,
				"currency": "USD", "metadata": map[string]any{"tenant_id": tn.ID, "plan": "pro"},
			}
			tc.change(data)
			raw, err := json.Marshal(map[string]any{"event": "charge.success", "data": data})
			if err != nil {
				t.Fatal(err)
			}
			rec := b.webhook(t, raw, b.ps.Sign(raw))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ignored"`) {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
			}
			tp, err := b.db.GetTenantPlan(context.Background(), tn.ID)
			if err != nil || tp.Plan != billing.PlanFree {
				t.Fatalf("unusable charge changed plan: %+v, %v", tp, err)
			}
		})
	}
}

func TestBillingWebhookRejectsOversizedBodyAndSignedMissingEvent(t *testing.T) {
	b := newBillingAPI(t)
	raw := bytes.Repeat([]byte("x"), subscriptions.MaxWebhookBody+1)
	if rec := b.webhook(t, raw, b.ps.Sign(raw)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: %d %s", rec.Code, rec.Body)
	}
	raw = []byte(`{"data":{}}`)
	if rec := b.webhook(t, raw, b.ps.Sign(raw)); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "malformed_webhook") {
		t.Fatalf("signed body without event: %d %s", rec.Code, rec.Body)
	}
}

func TestPlanLimitAPIError(t *testing.T) {
	if got := subscriptions.PlanLimitAPIError(errors.New("storage unavailable"), true); got != nil {
		t.Fatalf("non-plan error converted to plan refusal: %+v", got)
	}
	wrapped := fmt.Errorf("database: %w: the free plan allows 500 emails per day", database.ErrPlanLimit)
	volume := subscriptions.PlanLimitAPIError(wrapped, true)
	if volume == nil || volume.Type != httpx.ErrRateLimited || volume.Code != "daily_send_limit_reached" ||
		volume.RetryAfter < 1 || volume.RetryAfter > 24*60*60 ||
		strings.Contains(volume.Message, "database:") || !strings.Contains(volume.Message, "500 emails per day") {
		t.Fatalf("volume refusal = %+v", volume)
	}
	cap := subscriptions.PlanLimitAPIError(wrapped, false)
	if cap == nil || cap.Type != httpx.ErrForbidden || cap.Code != "plan_limit_reached" || cap.RetryAfter != 0 || !strings.Contains(cap.Message, "top up") {
		t.Fatalf("cap refusal = %+v", cap)
	}
}

func TestSecondsUntilUTCMidnight(t *testing.T) {
	for _, tc := range []struct {
		at   time.Time
		want int
	}{
		{time.Date(2026, time.September, 25, 0, 0, 0, 0, time.UTC), 86400},
		{time.Date(2026, time.September, 25, 12, 0, 0, 0, time.UTC), 43200},
		{time.Date(2026, time.September, 25, 23, 59, 59, 500000000, time.UTC), 1},
	} {
		if got := subscriptions.SecondsUntilUTCMidnight(tc.at); got != tc.want {
			t.Errorf("secondsUntilUTCMidnight(%s) = %d, want %d", tc.at, got, tc.want)
		}
	}
}

func mustSign(t *testing.T, key string, body []byte) string {
	t.Helper()
	p, err := billing.NewPaystack(key, "")
	if err != nil {
		t.Fatal(err)
	}
	return p.Sign(body)
}

func TestBillingSubscriptionMembersOnly(t *testing.T) {
	b := newBillingAPI(t)
	ctx := context.Background()
	owner, _ := b.svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	org, _ := b.svc.CreateOrganization(ctx, owner.Human.ID, "Acme", "")
	other, _ := b.svc.SignUp(ctx, "Eve", "eve@example.com", "Hunter22hunter!")
	rec := b.do(t, "GET", "/v1/billing/subscription?tenant_id="+org.ID, owner.AccessToken, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"plan":"free"`) {
		t.Fatalf("member: %d %s", rec.Code, rec.Body)
	}
	if rec := b.do(t, "GET", "/v1/billing/subscription?tenant_id="+org.ID, other.AccessToken, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d", rec.Code)
	}
}

func TestBillingSubscriptionShowsActivePaidPeriod(t *testing.T) {
	b := newBillingAPI(t)
	ctx := context.Background()
	owner, err := b.svc.SignUp(ctx, "Ada", "ada@example.com", "Hunter22hunter!")
	if err != nil {
		t.Fatal(err)
	}
	org, err := b.svc.CreateOrganization(ctx, owner.Human.ID, "Acme", "")
	if err != nil {
		t.Fatal(err)
	}
	const period = 30 * 24 * time.Hour
	before := time.Now().UTC()
	if err := b.db.ApplyPlanPayment(ctx, database.Payment{Reference: "ref-active", TenantID: org.ID, Plan: billing.PlanPro, Amount: 2000, Currency: "USD"}, period); err != nil {
		t.Fatal(err)
	}
	rec := b.do(t, http.MethodGet, "/v1/billing/subscription?tenant_id="+org.ID, owner.AccessToken, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var got subscriptions.SubscriptionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.TenantID != org.ID || got.Plan != billing.PlanPro || got.Status != "active" || got.CurrentPeriodEnd == nil {
		t.Fatalf("subscription = %+v", got)
	}
	gotEnd, err := time.Parse(time.RFC3339, *got.CurrentPeriodEnd)
	if err != nil {
		t.Fatal(err)
	}
	if d := gotEnd.Sub(before.Add(period)); d < -5*time.Second || d > 5*time.Second {
		t.Fatalf("current_period_end = %v, want ~= now+%v (before=%v)", gotEnd, period, before)
	}
}

// Self-hosted: with no BillingConfig the routes do not exist and nothing is enforced.
func TestBillingRoutesAbsentWhenNotConfigured(t *testing.T) {
	mux, db, _ := setupMux(t)
	if db.PlanEnforcementEnabled() {
		t.Fatal("enforcement must default to off")
	}
	for _, p := range []string{"/v1/billing/webhook", "/v1/billing/checkout"} {
		req := httptest.NewRequest("POST", p, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("%s reachable without billing configured", p)
		}
	}
}

func TestPlanEnforcementAtAPI(t *testing.T) {
	mux, db, tenantID := setupSendMux(t) // example.com verified: 1 domain
	ctx := context.Background()
	send := func() int {
		return doJSON(t, mux, "POST", "/v1/emails", map[string]any{"from": "a@example.com", "to": []string{"x@dest.example"}, "subject": "s", "text": "t"}).Code
	}
	// Off: webhooks allowed on free, sends allowed.
	if c := send(); c != http.StatusAccepted {
		t.Fatalf("send with enforcement off: %d", c)
	}
	db.EnablePlanEnforcement()

	// Webhooks: free gets one endpoint, so the first is past the plan gate
	// (this harness's webhook service then rejects the non-HTTPS URL on its
	// own validation). The per-endpoint cap is covered in the database tests.
	wh := map[string]any{"url": "http://127.0.0.1:9876/h", "events": []string{"email.failed"}}
	if rec := doJSON(t, mux, "POST", "/v1/webhooks", wh); strings.Contains(rec.Body.String(), "plan_limit_reached") {
		t.Fatalf("free first webhook: %d %s", rec.Code, rec.Body)
	}
	if _, err := db.InsertWebhookSubscription(ctx, database.NewWebhookSubscription{
		TenantID: tenantID, URL: "https://hooks.example.com/1",
		SecretCiphertext: []byte("c"), SecretNonce: []byte("n"), EventTypes: []string{"email.failed"},
	}); err != nil {
		t.Fatal(err)
	}
	if rec := doJSON(t, mux, "POST", "/v1/webhooks", wh); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "plan_limit_reached") {
		t.Fatalf("free second webhook: %d %s", rec.Code, rec.Body)
	}
	// Domains: free cap 2 (1 already).
	for i := 0; i < 1; i++ {
		if rec := doJSON(t, mux, "POST", "/v1/domains", map[string]any{"name": "d" + string(rune('a'+i)) + ".example.org"}); rec.Code != http.StatusCreated {
			t.Fatalf("domain %d under cap: %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := doJSON(t, mux, "POST", "/v1/domains", map[string]any{"name": "over.example.org"}); rec.Code != http.StatusForbidden {
		t.Fatalf("3rd domain: %d %s", rec.Code, rec.Body)
	}
	// Daily volume: fill today to the free cap, then the next send is 429.
	if err := fillToday(ctx, db, tenantID, 500); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, mux, "POST", "/v1/emails", map[string]any{"from": "a@example.com", "to": []string{"x@dest.example"}, "subject": "s", "text": "t"})
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "daily_send_limit_reached") || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("over daily cap: %d %s", rec.Code, rec.Body)
	}
	if err := db.ApplyTopUp(ctx, database.TopUp{Reference: "r", TenantID: tenantID, AmountCents: 1000, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	if c := send(); c != http.StatusAccepted {
		t.Fatalf("send after top-up: %d", c)
	}
	if tp, _ := db.GetTenantPlan(ctx, tenantID); tp.CreditEmails != 9_999 {
		t.Fatalf("credits after one paid email = %d, want 9999", tp.CreditEmails)
	}
	// Past the plan gate (this harness's webhook service then rejects the
	// non-HTTPS URL on its own validation, which is fine here).
	if rec := doJSON(t, mux, "POST", "/v1/webhooks", wh); strings.Contains(rec.Body.String(), "plan_limit_reached") {
		t.Fatalf("pro webhook: %d %s", rec.Code, rec.Body)
	}
}

// fillToday inserts messages until the tenant has n created today.
func fillToday(ctx context.Context, db *database.DB, tenantID string, n int) error {
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("fill%028d", i)
		if _, err := db.InsertMessage(ctx, database.NewMessage{
			ID: id, TenantID: tenantID, MailFrom: "<a@example.com>", FromHeader: "a@example.com",
			Subject: "s", MessageIDHeader: "<" + id + "@mailx.local>",
			Recipients: []database.RecipientInput{{Address: "<bob@example.com>"}},
		}); err != nil {
			return err
		}
	}
	return nil
}

func TestBroadcastPlanGate(t *testing.T) {
	a := newDKIMAPI(t)
	f := setupBroadcastReady(t, a, "acme")
	a.db.EnablePlanEnforcement()
	rec := doJSON(t, f.h, "POST", "/v1/broadcasts", f.body(nil))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "plan_limit_reached") {
		t.Fatalf("free broadcast: %d %s", rec.Code, rec.Body)
	}
}

// Sends racing for the last email of the day: exactly one is accepted, and a refused
// send never leaves its content on disk (deliver and forget), whether it was
// refused by the early check or inside the saving transaction (DEC-259).
func TestRacingSendsForLastEmailLeaveNoContent(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	tenant := newTestTenant(t, db)
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(ctx, tenant.ID, "k", []string{string(auth.ScopeEmailsSend)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := authInjector{next: newMux(emails.NewEmailHandler(db, store), authSvc, func() error { return nil }), token: gen.Raw}
	verifyTestDomain(t, db, tenant.ID, "example.com")
	// Leave exactly one free email today and no credit.
	if err := fillToday(ctx, db, tenant.ID, 499); err != nil {
		t.Fatal(err)
	}
	before, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	const racers = 20
	codes := make(chan int, racers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes <- doJSON(t, mux, "POST", "/v1/emails", map[string]any{"from": "a@example.com", "to": []string{"x@dest.example"}, "subject": "s", "text": "t"}).Code
		}()
	}
	close(start)
	wg.Wait()
	close(codes)
	accepted := 0
	for c := range codes {
		switch c {
		case http.StatusAccepted:
			accepted++
		case http.StatusTooManyRequests:
		default:
			t.Fatalf("unexpected status %d", c)
		}
	}
	after, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if accepted != 1 || len(after)-len(before) != 1 {
		t.Fatalf("accepted=%d new files=%d; want 1 and 1 (no orphaned content)", accepted, len(after)-len(before))
	}
}

func TestUsageEndpoint(t *testing.T) {
	mux, db, tenantID := setupSendMux(t)
	ctx := context.Background()
	get := func() subscriptions.Usage {
		t.Helper()
		rec := doJSON(t, mux, "GET", "/v1/usage", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("usage: %d %s", rec.Code, rec.Body)
		}
		var u subscriptions.Usage
		if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	if u := get(); u.Metered || u.Plan != "free" {
		t.Fatalf("self-hosted usage = %+v", u)
	}
	db.EnablePlanEnforcement()
	if err := db.ApplyTopUp(ctx, database.TopUp{Reference: "u1", TenantID: tenantID, AmountCents: 1000, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	if c := doJSON(t, mux, "POST", "/v1/emails", map[string]any{"from": "a@example.com", "to": []string{"x@dest.example", "y@dest.example"}, "subject": "s", "text": "t"}).Code; c != http.StatusAccepted {
		t.Fatalf("send: %d", c)
	}
	u := get()
	if !u.Metered || u.Plan != "payg" || u.CreditEmails != 10_000 || u.UsedToday != 2 || u.FreeLeftToday != 498 || u.FreeDaily != 500 || u.DailyCap != 20_000 {
		t.Fatalf("usage after top-up and one email to two people = %+v", u)
	}
}
