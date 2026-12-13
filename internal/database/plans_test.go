package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/billing"
)

func setPlan(t *testing.T, db *DB, tenantID, plan string) {
	t.Helper()
	if _, err := db.pool.Exec(context.Background(), `UPDATE tenants SET plan = $2 WHERE id = $1`, tenantID, plan); err != nil {
		t.Fatal(err)
	}
}

func TestNewTenantDefaultsToFreePlan(t *testing.T) {
	db := newTestDB(t)
	tn := newTestTenant(t, db)
	tp, err := db.GetTenantPlan(context.Background(), tn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tp.Plan != "free" || tp.Status != "active" || tp.CurrentPeriodEnd != nil || tp.PaystackCustomerCode != nil {
		t.Fatalf("unexpected default plan state %+v", tp)
	}
}

// Self-hosted (enforcement off): every check is inert even far over the Free caps.
func TestPlanChecksInertWhenEnforcementDisabled(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tn := newTestTenant(t, db)
	for i := 0; i < 6; i++ {
		if _, err := db.CreateDomain(ctx, tn.ID, fmt.Sprintf("d%d.example.com", i), fmt.Sprintf("tok%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.CheckDomainLimit(ctx, tn.ID); err != nil {
		t.Fatalf("domain check fired with enforcement off: %v", err)
	}
	if err := db.CheckFeature(ctx, tn.ID, "broadcasts"); err != nil {
		t.Fatalf("broadcast check fired with enforcement off: %v", err)
	}
	if err := db.CheckFeature(ctx, tn.ID, "webhooks"); err != nil {
		t.Fatalf("webhook check fired with enforcement off: %v", err)
	}
	if err := db.CheckDailySendLimit(ctx, tn.ID, 1_000_000); err != nil {
		t.Fatalf("daily check fired with enforcement off: %v", err)
	}
	if err := db.CheckMemberLimit(ctx, tn.ID); err != nil {
		t.Fatalf("member check fired with enforcement off: %v", err)
	}
	if got := db.DefaultRetentionDaysFor("free"); got != DefaultRetentionDays {
		t.Fatalf("retention default with enforcement off = %d, want %d", got, DefaultRetentionDays)
	}
}

func TestDomainLimit(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	tn := newTestTenant(t, db)
	for i := 0; i < 2; i++ {
		if err := db.CheckDomainLimit(ctx, tn.ID); err != nil {
			t.Fatalf("domain %d under cap refused: %v", i, err)
		}
		if _, err := db.CreateDomain(ctx, tn.ID, fmt.Sprintf("d%d.example.com", i), fmt.Sprintf("tok%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.CheckDomainLimit(ctx, tn.ID); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("3rd domain on free: want ErrPlanLimit, got %v", err)
	}
	setPlan(t, db, tn.ID, "pro")
	if err := db.CheckDomainLimit(ctx, tn.ID); err != nil {
		t.Fatalf("pro is unlimited: %v", err)
	}
}

func TestFeatureGates(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	tn := newTestTenant(t, db)
	if err := db.CheckFeature(ctx, tn.ID, "broadcasts"); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("free broadcasts: want ErrPlanLimit, got %v", err)
	}
	if err := db.CheckFeature(ctx, tn.ID, "webhooks"); err != nil {
		t.Fatalf("free webhooks refused: %v", err)
	}
	setPlan(t, db, tn.ID, "pro")
	for _, f := range []string{"broadcasts", "webhooks"} {
		if err := db.CheckFeature(ctx, tn.ID, f); err != nil {
			t.Fatalf("pro %s refused: %v", f, err)
		}
	}
}

// Free allows one active webhook endpoint; a disabled one frees the slot.
// Pro has no cap.
func TestWebhookEndpointLimit(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	tn := newTestTenant(t, db)
	add := func(i int) WebhookSubscription {
		t.Helper()
		ws, err := db.InsertWebhookSubscription(ctx, NewWebhookSubscription{
			TenantID: tn.ID, URL: fmt.Sprintf("https://hooks.example.com/%d", i),
			SecretCiphertext: []byte("c"), SecretNonce: []byte("n"), EventTypes: []string{"email.failed"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return ws
	}
	if err := db.CheckWebhookLimit(ctx, tn.ID); err != nil {
		t.Fatalf("first endpoint on free refused: %v", err)
	}
	first := add(1)
	if err := db.CheckWebhookLimit(ctx, tn.ID); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("second endpoint on free: want ErrPlanLimit, got %v", err)
	}
	if err := db.DisableWebhookSubscription(ctx, tn.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckWebhookLimit(ctx, tn.ID); err != nil {
		t.Fatalf("disabled endpoint still counted: %v", err)
	}
	add(2)
	setPlan(t, db, tn.ID, "pro")
	add(3)
	if err := db.CheckWebhookLimit(ctx, tn.ID); err != nil {
		t.Fatalf("pro is unlimited: %v", err)
	}
}

func setUsageToday(t *testing.T, db *DB, tenantID string, n int64) {
	t.Helper()
	if _, err := db.pool.Exec(context.Background(), `
		INSERT INTO tenant_daily_usage (tenant_id, day, recipients) VALUES ($1, `+utcDay+`, $2)
		ON CONFLICT (tenant_id, day) DO UPDATE SET recipients = EXCLUDED.recipients`, tenantID, n); err != nil {
		t.Fatal(err)
	}
}

func setCredits(t *testing.T, db *DB, tenantID string, n int64) {
	t.Helper()
	if _, err := db.pool.Exec(context.Background(), `UPDATE tenants SET credit_emails = $2 WHERE id = $1`, tenantID, n); err != nil {
		t.Fatal(err)
	}
}

func creditsOf(t *testing.T, db *DB, tenantID string) int64 {
	t.Helper()
	tp, err := db.GetTenantPlan(context.Background(), tenantID)
	if err != nil {
		t.Fatal(err)
	}
	return tp.CreditEmails
}

// The early check: the free allowance, then credits, then the daily cap.
func TestDailySendLimit(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	tn := newTestTenant(t, db)
	setUsageToday(t, db, tn.ID, 499)
	if err := db.CheckDailySendLimit(ctx, tn.ID, 1); err != nil {
		t.Fatalf("500th free email refused: %v", err)
	}
	if err := db.CheckDailySendLimit(ctx, tn.ID, 2); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("501st on free: want ErrPlanLimit, got %v", err)
	}
	// Yesterday's usage does not count toward today.
	if _, err := db.pool.Exec(ctx, `UPDATE tenant_daily_usage SET day = day - 1 WHERE tenant_id = $1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckDailySendLimit(ctx, tn.ID, 500); err != nil {
		t.Fatalf("new day refused: %v", err)
	}
	// Pay as you go: past the free 500 needs one credit per recipient.
	setPlan(t, db, tn.ID, "payg")
	setUsageToday(t, db, tn.ID, 500)
	setCredits(t, db, tn.ID, 3)
	if err := db.CheckDailySendLimit(ctx, tn.ID, 3); err != nil {
		t.Fatalf("3 paid with 3 credits refused: %v", err)
	}
	if err := db.CheckDailySendLimit(ctx, tn.ID, 4); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("4 paid with 3 credits: want ErrPlanLimit, got %v", err)
	}
	// Daily safety cap holds even with plenty of credit.
	setCredits(t, db, tn.ID, 1_000_000)
	setUsageToday(t, db, tn.ID, 0)
	if err := db.CheckDailySendLimit(ctx, tn.ID, 20_000); err != nil {
		t.Fatalf("payg 20k refused: %v", err)
	}
	if err := db.CheckDailySendLimit(ctx, tn.ID, 20_001); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("payg over 20k: want ErrPlanLimit, got %v", err)
	}
}

func messageTo(t *testing.T, tenantID string, n int) NewMessage {
	t.Helper()
	m := sampleNewMessage(t, tenantID)
	m.Recipients = nil
	for i := 0; i < n; i++ {
		m.Recipients = append(m.Recipients, RecipientInput{Address: fmt.Sprintf("<r%d@example.com>", i), HeaderKind: strPtr("to")})
	}
	return m
}

// The authoritative charge inside InsertMessage: free first, then credits,
// per recipient; a refused send records nothing and charges nothing.
func TestInsertMessageChargesPastFreeAllowance(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	tn := newTestTenant(t, db)
	setPlan(t, db, tn.ID, "payg")
	setUsageToday(t, db, tn.ID, 498)
	setCredits(t, db, tn.ID, 5)

	// 3 recipients: 2 free, 1 paid.
	if _, err := db.InsertMessage(ctx, messageTo(t, tn.ID, 3)); err != nil {
		t.Fatal(err)
	}
	if got := creditsOf(t, db, tn.ID); got != 4 {
		t.Fatalf("credits after 1 paid recipient = %d, want 4", got)
	}
	// Suppressed recipients are recorded but not charged.
	m := messageTo(t, tn.ID, 3)
	m.UnbilledRecipients = 2
	if _, err := db.InsertMessage(ctx, m); err != nil {
		t.Fatal(err)
	}
	if got := creditsOf(t, db, tn.ID); got != 3 {
		t.Fatalf("credits after 1 billable of 3 = %d, want 3", got)
	}
	// 4 paid recipients with 3 credits: refused, nothing recorded or taken.
	refused := messageTo(t, tn.ID, 4)
	if _, err := db.InsertMessage(ctx, refused); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("over balance: want ErrPlanLimit, got %v", err)
	}
	if _, err := db.GetMessage(ctx, tn.ID, refused.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("refused message was recorded: %v", err)
	}
	u, err := db.GetUsage(ctx, tn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.UsedToday != 502 || u.CreditEmails != 3 {
		t.Fatalf("after refusal usage=%d credits=%d, want 502/3", u.UsedToday, u.CreditEmails)
	}
}

// Concurrent sends can never spend the same credit or go below zero.
func TestChargeSendConcurrent(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	tn := newTestTenant(t, db)
	setPlan(t, db, tn.ID, "payg")
	setUsageToday(t, db, tn.ID, billing.FreeDailyEmails)
	setCredits(t, db, tn.ID, 5)
	const racers = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, limited := 0, 0
	for i := 0; i < racers; i++ {
		m := messageTo(t, tn.ID, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := db.InsertMessage(ctx, m)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrPlanLimit):
				limited++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 5 || limited != racers-5 || creditsOf(t, db, tn.ID) != 0 {
		t.Fatalf("ok=%d limited=%d credits=%d; want 5/%d/0", ok, limited, creditsOf(t, db, tn.ID), racers-5)
	}
}

// Self-hosted: nothing is counted or charged.
func TestChargeSendInertWhenNotEnforced(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tn := newTestTenant(t, db)
	if _, err := db.InsertMessage(ctx, messageTo(t, tn.ID, 3)); err != nil {
		t.Fatal(err)
	}
	u, err := db.GetUsage(ctx, tn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.Metered || u.UsedToday != 0 {
		t.Fatalf("self-hosted usage = %+v, want unmetered and 0", u)
	}
}

func TestApplyTopUp(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tn := newTestTenant(t, db)
	topUp := TopUp{Reference: "top-1", TenantID: tn.ID, AmountCents: 1000, Currency: "USD", CustomerCode: "CUS_1"}
	if err := db.ApplyTopUp(ctx, topUp); err != nil {
		t.Fatal(err)
	}
	tp, err := db.GetTenantPlan(ctx, tn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tp.Plan != "payg" || tp.CreditEmails != 10_000 || tp.PaystackCustomerCode == nil || *tp.PaystackCustomerCode != "CUS_1" {
		t.Fatalf("after $10 top-up: %+v", tp)
	}
	if err := db.ApplyTopUp(ctx, topUp); !errors.Is(err, ErrPaymentAlreadyApplied) {
		t.Fatalf("replay: want ErrPaymentAlreadyApplied, got %v", err)
	}
	other := newTestTenant(t, db)
	reused := topUp
	reused.TenantID = other.ID
	if err := db.ApplyTopUp(ctx, reused); !errors.Is(err, ErrPaymentAlreadyApplied) {
		t.Fatalf("reference reused for another tenant: want ErrPaymentAlreadyApplied, got %v", err)
	}
	if creditsOf(t, db, tn.ID) != 10_000 || creditsOf(t, db, other.ID) != 0 {
		t.Fatal("a replay changed a balance")
	}
	if err := db.ApplyTopUp(ctx, TopUp{Reference: "top-2", TenantID: tn.ID, AmountCents: 999, Currency: "USD"}); err == nil {
		t.Fatal("top-up under the minimum accepted")
	}
	if err := db.ApplyTopUp(ctx, TopUp{Reference: "top-3", TenantID: "no-such-tenant", AmountCents: 1000, Currency: "USD"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown tenant: want ErrNotFound, got %v", err)
	}
}

func newOwnedOrg(t *testing.T, db *DB, email string) (Human, Tenant) {
	t.Helper()
	h, err := db.CreateHuman(context.Background(), "Owner", email, "x")
	if err != nil {
		t.Fatal(err)
	}
	tn, err := db.CreateOrganization(context.Background(), h.ID, "Org "+email)
	if err != nil {
		t.Fatal(err)
	}
	return h, tn
}

func TestMemberCapAtAccept(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	owner, tn := newOwnedOrg(t, db, "owner@example.com")
	now := time.Now().UTC()
	inv, err := db.CreateOrgInvitation(ctx, tn.ID, owner.ID, "a@example.com", "hash-a", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	// Free: owner only.
	if err := db.CheckMemberLimit(ctx, tn.ID); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("free invite-time check: want ErrPlanLimit, got %v", err)
	}
	if _, err := db.AcceptOrgInvitationWithSignup(ctx, inv.ID, tn.ID, "A", "a@example.com", "x", now); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("free accept: want ErrPlanLimit, got %v", err)
	}
	// Refusal rolled back: the invitation is still usable after upgrading.
	setPlan(t, db, tn.ID, "pro")
	if err := db.CheckMemberLimit(ctx, tn.ID); err != nil {
		t.Fatalf("pro invite-time check: %v", err)
	}
	if _, err := db.AcceptOrgInvitationWithSignup(ctx, inv.ID, tn.ID, "A", "a@example.com", "x", now); err != nil {
		t.Fatalf("pro accept after upgrade: %v", err)
	}
	// Existing-human path at the cap is refused too.
	if _, err := db.pool.Exec(ctx, `UPDATE tenants SET plan = 'free' WHERE id = $1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateHuman(ctx, "B", "b@example.com", "x")
	if err != nil {
		t.Fatal(err)
	}
	invB, err := db.CreateOrgInvitation(ctx, tn.ID, owner.ID, "b@example.com", "hash-b", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcceptOrgInvitationForExistingHuman(ctx, invB.ID, tn.ID, b.ID, now); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("existing-human accept over cap: want ErrPlanLimit, got %v", err)
	}
}

// Concurrent accepts must not push an org over its cap: the tenant row lock
// serializes them (DEC-223). Plus = 5 members; owner + 4 slots, 8 racers.
func TestMemberCapConcurrentAccepts(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	owner, tn := newOwnedOrg(t, db, "owner@example.com")
	setPlan(t, db, tn.ID, "pro")
	now := time.Now().UTC()
	capMembers := billing.PlanFor(billing.PlanPro).Members
	racers := capMembers + 2 // owner holds one seat, so three racers lose
	ids := make([]string, racers)
	for i := range ids {
		inv, err := db.CreateOrgInvitation(ctx, tn.ID, owner.ID, fmt.Sprintf("r%d@example.com", i), fmt.Sprintf("hash-%d", i), now.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = inv.ID
	}
	var wg sync.WaitGroup
	results := make(chan error, racers)
	start := make(chan struct{})
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := db.AcceptOrgInvitationWithSignup(ctx, ids[i], tn.ID, "R", fmt.Sprintf("r%d@example.com", i), "x", now)
			results <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	ok, limited := 0, 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrPlanLimit):
			limited++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	var members int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM tenant_members WHERE tenant_id = $1`, tn.ID).Scan(&members); err != nil {
		t.Fatal(err)
	}
	if ok != capMembers-1 || limited != 3 || members != capMembers {
		t.Fatalf("ok=%d limited=%d members=%d; want %d/3/%d", ok, limited, members, capMembers-1, capMembers)
	}
}

func TestRetentionDefaultFollowsPlanWhenEnforced(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	free := newTestTenant(t, db)
	pro := newTestTenant(t, db)
	setPlan(t, db, pro.ID, "pro")
	fm, err := db.InsertMessage(ctx, sampleNewMessage(t, free.ID))
	if err != nil {
		t.Fatal(err)
	}
	pm, err := db.InsertMessage(ctx, sampleNewMessage(t, pro.ID))
	if err != nil {
		t.Fatal(err)
	}
	tenDaysAgo := time.Now().UTC().Add(-10 * 24 * time.Hour)
	for _, id := range []string{fm.ID, pm.ID} {
		backdateMessage(t, db, id, tenDaysAgo)
		markMessageTerminal(t, db, id, "delivered")
	}
	purged, err := db.PurgeExpiredMessages(ctx, noopDeleteDisk)
	if err != nil {
		t.Fatal(err)
	}
	if len(purged) != 1 || purged[0] != fm.ID {
		t.Fatalf("free (7d) message should be purged, pro (90d) kept; purged=%v", purged)
	}
	if db.DefaultRetentionDaysFor("pro") != billing.PlanFor("pro").RetentionDays {
		t.Fatal("DefaultRetentionDaysFor ignores plan under enforcement")
	}
}

func TestRetentionDefaultFlatWhenNotEnforced(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	free := newTestTenant(t, db)
	fm, err := db.InsertMessage(ctx, sampleNewMessage(t, free.ID))
	if err != nil {
		t.Fatal(err)
	}
	backdateMessage(t, db, fm.ID, time.Now().UTC().Add(-10*24*time.Hour))
	markMessageTerminal(t, db, fm.ID, "delivered")
	purged, err := db.PurgeExpiredMessages(ctx, noopDeleteDisk)
	if err != nil {
		t.Fatal(err)
	}
	if len(purged) != 0 {
		t.Fatalf("self-hosted free tenant must keep the flat 90-day default; purged=%v", purged)
	}
}

func TestApplyPlanPaymentAndReplay(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tn := newTestTenant(t, db)
	const period = 30 * 24 * time.Hour
	before := time.Now().UTC()
	p := Payment{Reference: "ref-1", TenantID: tn.ID, Plan: "pro", Amount: 2000, Currency: "USD", CustomerCode: "CUS_1"}
	if err := db.ApplyPlanPayment(ctx, p, period); err != nil {
		t.Fatal(err)
	}
	tp, _ := db.GetTenantPlan(ctx, tn.ID)
	if tp.Plan != "pro" || tp.Status != "active" || tp.CurrentPeriodEnd == nil || tp.PaystackCustomerCode == nil {
		t.Fatalf("unexpected plan after payment: %+v", tp)
	}
	firstEnd := *tp.CurrentPeriodEnd
	if d := firstEnd.Sub(before.Add(period)); d < -5*time.Second || d > 5*time.Second {
		t.Fatalf("expected period_end ~= now+%v, got %v (before=%v)", period, firstEnd, before)
	}
	// Replay must change nothing.
	if err := db.ApplyPlanPayment(ctx, p, 60*24*time.Hour); !errors.Is(err, ErrPaymentAlreadyApplied) {
		t.Fatalf("replay: want ErrPaymentAlreadyApplied, got %v", err)
	}
	tp, _ = db.GetTenantPlan(ctx, tn.ID)
	if !tp.CurrentPeriodEnd.Equal(firstEnd) {
		t.Fatalf("replay extended the period to %v", tp.CurrentPeriodEnd)
	}
	// A genuine renewal of the SAME plan while still active EXTENDS from
	// the existing period_end, not from now (CodeRabbit, PR #24) - an
	// owner renewing early must not lose the remaining paid days.
	p2 := Payment{Reference: "ref-2", TenantID: tn.ID, Plan: "pro", Amount: 2000, Currency: "USD"}
	if err := db.ApplyPlanPayment(ctx, p2, period); err != nil {
		t.Fatal(err)
	}
	tp, _ = db.GetTenantPlan(ctx, tn.ID)
	wantExtended := firstEnd.Add(period)
	if d := tp.CurrentPeriodEnd.Sub(wantExtended); d < -5*time.Second || d > 5*time.Second {
		t.Fatalf("expected renewal to extend from the prior period_end (~%v), got %v", wantExtended, tp.CurrentPeriodEnd)
	}
	// A PLAN CHANGE (not the same plan) starts a fresh period from now,
	// rather than carrying over time priced under the old plan. Only Pro
	// is sold now, so the change is from the retired 'plus' value the
	// schema still allows (DEC-258).
	setPlan(t, db, tn.ID, "plus")
	beforeUpgrade := time.Now().UTC()
	p3 := Payment{Reference: "ref-3", TenantID: tn.ID, Plan: "pro", Amount: 2000, Currency: "USD"}
	if err := db.ApplyPlanPayment(ctx, p3, period); err != nil {
		t.Fatal(err)
	}
	tp, _ = db.GetTenantPlan(ctx, tn.ID)
	if tp.Plan != "pro" {
		t.Fatalf("expected plan changed to pro, got %v", tp.Plan)
	}
	if d := tp.CurrentPeriodEnd.Sub(beforeUpgrade.Add(period)); d < -5*time.Second || d > 5*time.Second {
		t.Fatalf("expected an upgrade to start a fresh period from now, got %v", tp.CurrentPeriodEnd)
	}

	p.Reference, p.TenantID = "ref-unknown", "no-such-tenant"
	if err := db.ApplyPlanPayment(ctx, p, period); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown tenant: want ErrNotFound, got %v", err)
	}
	p.TenantID, p.Plan = tn.ID, "free"
	if err := db.ApplyPlanPayment(ctx, p, period); err == nil {
		t.Fatal("free is not purchasable")
	}
}

func TestApplyPlanPaymentReferenceCannotBeReusedForAnotherTenant(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	first := newTestTenant(t, db)
	second := newTestTenant(t, db)
	const period = 30 * 24 * time.Hour
	before := time.Now().UTC()
	if err := db.ApplyPlanPayment(ctx, Payment{Reference: "shared-ref", TenantID: first.ID, Plan: billing.PlanPro, Amount: 2000, Currency: "USD"}, period); err != nil {
		t.Fatal(err)
	}
	if err := db.ApplyPlanPayment(ctx, Payment{Reference: "shared-ref", TenantID: second.ID, Plan: billing.PlanPro, Amount: 2000, Currency: "USD"}, 60*24*time.Hour); !errors.Is(err, ErrPaymentAlreadyApplied) {
		t.Fatalf("reused payment reference: want ErrPaymentAlreadyApplied, got %v", err)
	}
	firstPlan, err := db.GetTenantPlan(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	secondPlan, err := db.GetTenantPlan(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d := firstPlan.CurrentPeriodEnd.Sub(before.Add(period)); firstPlan.Plan != billing.PlanPro || firstPlan.CurrentPeriodEnd == nil || d < -5*time.Second || d > 5*time.Second ||
		secondPlan.Plan != billing.PlanFree || secondPlan.CurrentPeriodEnd != nil {
		t.Fatalf("replayed reference changed plan state: first=%+v second=%+v", firstPlan, secondPlan)
	}
}

func TestDowngradeLapsedPlans(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	lapsed := newTestTenant(t, db)
	current := newTestTenant(t, db)
	now := time.Now().UTC()
	if err := db.ApplyPlanPayment(ctx, Payment{Reference: "a", TenantID: lapsed.ID, Plan: "pro", Amount: 2000, Currency: "USD"}, -time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := db.ApplyPlanPayment(ctx, Payment{Reference: "b", TenantID: current.ID, Plan: "pro", Amount: 2000, Currency: "USD"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	n, err := db.DowngradeLapsedPlans(ctx, now)
	if err != nil || n != 1 {
		t.Fatalf("downgraded %d, err %v; want 1", n, err)
	}
	tp, _ := db.GetTenantPlan(ctx, lapsed.ID)
	if tp.Plan != "free" || tp.Status != "lapsed" {
		t.Fatalf("lapsed tenant: %+v", tp)
	}
	// The lapsed tenant's retention window must be pinned to its former
	// plan's window (Pro), NOT silently shrunk to Free's 7 - a real
	// data-loss bug the review caught (PR #24): without this, the next
	// retention-purge run would hard-delete anything between 7 and 90
	// days old for every tenant whose paid plan just lapsed.
	lp, err := db.GetTenant(ctx, lapsed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := billing.PlanFor(billing.PlanPro).RetentionDays; lp.RetentionDays == nil || *lp.RetentionDays != want {
		t.Fatalf("expected retention_days pinned to %d (pro) on lapse, got %v", want, lp.RetentionDays)
	}
	tp, _ = db.GetTenantPlan(ctx, current.ID)
	if tp.Plan != "pro" || tp.Status != "active" {
		t.Fatalf("current tenant must be untouched: %+v", tp)
	}
	if n, _ := db.DowngradeLapsedPlans(ctx, now); n != 0 {
		t.Fatalf("second run downgraded %d; want 0 (idempotent)", n)
	}
}

// A monthly tenant that tops up becomes pay as you go for good: the old
// monthly expiry is cleared and the lapse job never moves payg to free.
func TestTopUpEndsMonthlyExpiry(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tn := newTestTenant(t, db)
	if err := db.ApplyPlanPayment(ctx, Payment{Reference: "m", TenantID: tn.ID, Plan: "pro", Amount: 2000, Currency: "USD"}, -time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := db.ApplyTopUp(ctx, TopUp{Reference: "t", TenantID: tn.ID, AmountCents: 1000, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	if n, err := db.DowngradeLapsedPlans(ctx, time.Now().UTC()); err != nil || n != 0 {
		t.Fatalf("lapse job changed %d tenants, err %v; want 0", n, err)
	}
	tp, _ := db.GetTenantPlan(ctx, tn.ID)
	if tp.Plan != "payg" || tp.Status != "active" || tp.CurrentPeriodEnd != nil {
		t.Fatalf("after top-up: %+v", tp)
	}
}

// A monthly payment settled after the tenant moved to pay as you go (a
// renewal still in flight during a top-up) becomes balance; it must not put
// the tenant back on an expiring monthly plan.
func TestLateMonthlyPaymentKeepsPayg(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tn := newTestTenant(t, db)
	if err := db.ApplyTopUp(ctx, TopUp{Reference: "t", TenantID: tn.ID, AmountCents: 1000, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	if err := db.ApplyPlanPayment(ctx, Payment{Reference: "late", TenantID: tn.ID, Plan: "pro", Amount: 2000, Currency: "USD"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	tp, _ := db.GetTenantPlan(ctx, tn.ID)
	if tp.Plan != "payg" || tp.CurrentPeriodEnd != nil || tp.CreditEmails != 30_000 {
		t.Fatalf("after late $20 payment: %+v; want payg, no expiry, 30,000 emails", tp)
	}
	var recorded int64
	if err := db.pool.QueryRow(ctx, `SELECT credits FROM billing_payments WHERE reference = 'late'`).Scan(&recorded); err != nil || recorded != 20_000 {
		t.Fatalf("payment record credits = %d, err %v; want 20000", recorded, err)
	}
	if err := db.ApplyPlanPayment(ctx, Payment{Reference: "late", TenantID: tn.ID, Plan: "pro", Amount: 2000, Currency: "USD"}, time.Hour); !errors.Is(err, ErrPaymentAlreadyApplied) {
		t.Fatalf("replay: want ErrPaymentAlreadyApplied, got %v", err)
	}
	if creditsOf(t, db, tn.ID) != 30_000 {
		t.Fatal("replay changed the balance")
	}
	if err := db.ApplyPlanPayment(ctx, Payment{Reference: "x", TenantID: "no-such-tenant", Plan: "pro", Amount: 2000, Currency: "USD"}, time.Hour); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown tenant: want ErrNotFound, got %v", err)
	}
}

// Tenants who paid for a retired monthly plan keep what they bought until it
// ends: sending past the free 500 needs no credits, only the plan's daily
// cap applies. Plus payments started before the switch still settle.
func TestRetiredMonthlyPlansSendWithoutCredit(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	for _, plan := range []string{"plus", "pro"} {
		tn := newTestTenant(t, db)
		if err := db.ApplyPlanPayment(ctx, Payment{Reference: "r-" + plan, TenantID: tn.ID, Plan: plan, Amount: billing.PlanFor(plan).PriceUSDCents, Currency: "USD"}, time.Hour); err != nil {
			t.Fatalf("%s payment: %v", plan, err)
		}
		setUsageToday(t, db, tn.ID, 600)
		if err := db.CheckDailySendLimit(ctx, tn.ID, 100); err != nil {
			t.Fatalf("%s past the free 500 refused: %v", plan, err)
		}
		cap := int64(billing.PlanFor(plan).DailySends)
		setUsageToday(t, db, tn.ID, cap)
		if err := db.CheckDailySendLimit(ctx, tn.ID, 1); !errors.Is(err, ErrPlanLimit) {
			t.Fatalf("%s past its daily cap: want ErrPlanLimit, got %v", plan, err)
		}
	}
}

// Rolling back 000037 would drop paid balances, so it is refused once any
// exist, and the balance survives the refusal.
func TestPayAsYouGoRollbackRefusedWithBalances(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tn := newTestTenant(t, db)
	if err := db.ApplyTopUp(ctx, TopUp{Reference: "t", TenantID: tn.ID, AmountCents: 1000, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	var latest int
	if err := db.pool.QueryRow(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&latest); err != nil {
		t.Fatal(err)
	}
	for v := latest; v > 37; v-- {
		if err := db.MigrateDownOne(ctx); err != nil {
			t.Fatalf("down from %d: %v", v, err)
		}
	}
	if err := db.MigrateDownOne(ctx); err == nil || !strings.Contains(err.Error(), "refusing to roll back 000037") {
		t.Fatalf("rollback with balances: want refusal, got %v", err)
	}
	if creditsOf(t, db, tn.ID) != 10_000 {
		t.Fatal("refused rollback changed the balance")
	}
}

// Many creates racing on a Free tenant with no endpoints: exactly one wins
// the single slot, the rest get ErrPlanLimit.
func TestWebhookEndpointCapConcurrent(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	tn := newTestTenant(t, db)
	var wg sync.WaitGroup
	var mu sync.Mutex
	const racers = 40
	won, refused := 0, 0
	start := make(chan struct{})
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := db.InsertWebhookSubscription(ctx, NewWebhookSubscription{
				TenantID: tn.ID, URL: fmt.Sprintf("https://hooks.example.com/r%d", i),
				SecretCiphertext: []byte("c"), SecretNonce: []byte("n"), EventTypes: []string{"email.failed"},
			})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				won++
			case errors.Is(err, ErrPlanLimit):
				refused++
			default:
				t.Errorf("racer %d: %v", i, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if won != 1 || refused != racers-1 {
		t.Fatalf("won %d, refused %d; want exactly 1 and %d", won, refused, racers-1)
	}
}

// Forces the overlap the racer test can miss: a create that starts while
// another is between its cap check and commit must wait, then be refused.
func TestWebhookEndpointCapWaitsForInFlightCreate(t *testing.T) {
	db := newTestDB(t)
	db.EnablePlanEnforcement()
	ctx := context.Background()
	tn := newTestTenant(t, db)
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := db.lockWebhookSlot(ctx, tx, tn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO webhook_subscriptions (id, tenant_id, url, secret_ciphertext, secret_nonce, event_types)
		VALUES ('wh_first', $1, 'https://hooks.example.com/first', 'c', 'n', ARRAY['email.failed'])`, tn.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := db.InsertWebhookSubscription(ctx, NewWebhookSubscription{
			TenantID: tn.ID, URL: "https://hooks.example.com/second",
			SecretCiphertext: []byte("c"), SecretNonce: []byte("n"), EventTypes: []string{"email.failed"},
		})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("second create finished while the first was in flight: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("second create after the first committed: want ErrPlanLimit, got %v", err)
	}
}
