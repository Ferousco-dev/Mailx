package database

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// autoTopUpTenant: pay as you go with $10 of credit (10,000 emails), a saved
// card, and automatic top-up ON: below $15, add $20, at most capCents.
func autoTopUpTenant(t *testing.T, db *DB, capCents int64) string {
	t.Helper()
	ctx := context.Background()
	tn := newTestTenant(t, db)
	if err := db.ApplyTopUp(ctx, TopUp{Reference: "ref_first_" + tn.ID, TenantID: tn.ID, AmountCents: 1000, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveRenewalAuthorization(ctx, tn.ID, []byte("ct"), []byte("nonce"), "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetAutoTopUp(ctx, tn.ID, true, 1500, 2000, capCents, time.Now()); err != nil {
		t.Fatal(err)
	}
	return tn.ID
}

// Many racing passes for one low balance: exactly one claim, one pending row.
func TestClaimAutoTopUpConcurrentExactlyOnce(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	id := autoTopUpTenant(t, db, 10000)
	now := time.Now()

	const racers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	var won []*TopUpClaim
	start := make(chan struct{})
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			// Distinct instants, so distinct references: only the lock and
			// the one-pending index can stop a second charge.
			c, err := db.ClaimAutoTopUp(ctx, id, now.Add(time.Duration(i)*time.Microsecond))
			if err != nil {
				t.Error(err)
				return
			}
			if c != nil {
				mu.Lock()
				won = append(won, c)
				mu.Unlock()
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if len(won) != 1 {
		t.Fatalf("winning claims = %d, want 1", len(won))
	}
	if won[0].Amount != 2000 || won[0].Email != "a@example.com" {
		t.Fatalf("claim = %+v", won[0])
	}
	var n int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM billing_topup_attempts WHERE tenant_id = $1`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("attempt rows = %d (%v), want 1", n, err)
	}
}

func TestClaimAutoTopUpPreconditionsAndCap(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	id := autoTopUpTenant(t, db, 4000) // room for exactly two $20 top-ups
	now := time.Now()

	// Balance at or above the trigger ($15 = 15,000 emails): no charge.
	setCredits(t, db, id, 15000)
	if c, err := db.ClaimAutoTopUp(ctx, id, now); err != nil || c != nil {
		t.Fatalf("balance at trigger: claim=%v err=%v", c, err)
	}
	setCredits(t, db, id, 14999)

	// Turned off: no charge.
	if _, err := db.SetAutoTopUp(ctx, id, false, 1500, 2000, 4000, now); err != nil {
		t.Fatal(err)
	}
	if c, _ := db.ClaimAutoTopUp(ctx, id, now); c != nil {
		t.Fatal("claimed while turned off")
	}
	if _, err := db.SetAutoTopUp(ctx, id, true, 1500, 2000, 4000, now); err != nil {
		t.Fatal(err)
	}

	// First charge; while it is pending (outcome unknown) nothing else.
	c1, err := db.ClaimAutoTopUp(ctx, id, now)
	if err != nil || c1 == nil {
		t.Fatalf("first claim: %v %v", c1, err)
	}
	if c, _ := db.ClaimAutoTopUp(ctx, id, now.Add(time.Hour)); c != nil {
		t.Fatal("second charge while one is pending")
	}
	if ok, err := db.FinishTopUpAttempt(ctx, c1.Reference, true, "", now); err != nil || !ok {
		t.Fatalf("finish: %v %v", ok, err)
	}
	if ok, _ := db.FinishTopUpAttempt(ctx, c1.Reference, false, "late", now); ok {
		t.Fatal("a settled attempt was rewritten")
	}

	// Second charge fits the cap ($40); a third would not.
	c2, _ := db.ClaimAutoTopUp(ctx, id, now.Add(time.Minute))
	if c2 == nil {
		t.Fatal("second charge within the cap was refused")
	}
	if _, err := db.FinishTopUpAttempt(ctx, c2.Reference, true, "", now); err != nil {
		t.Fatal(err)
	}
	if c, _ := db.ClaimAutoTopUp(ctx, id, now.Add(2*time.Minute)); c != nil {
		t.Fatal("charged past the monthly cap")
	}
	a, _ := db.GetAutoTopUp(ctx, id, now.Add(2*time.Minute))
	if a.SpentCents != 4000 {
		t.Fatalf("spent = %d, want 4000", a.SpentCents)
	}
	// 30 days later the window has moved on.
	if c, _ := db.ClaimAutoTopUp(ctx, id, now.Add(AutoTopUpWindow+time.Hour)); c == nil {
		t.Fatal("cap did not reset after the 30-day window")
	}
}

// A failed charge turns automatic top-up off, so a bad card is never retried.
func TestFinishTopUpFailureTurnsItOff(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	id := autoTopUpTenant(t, db, 10000)
	setCredits(t, db, id, 0)
	c, _ := db.ClaimAutoTopUp(ctx, id, time.Now())
	if c == nil {
		t.Fatal("no claim")
	}
	if ok, err := db.FinishTopUpAttempt(ctx, c.Reference, false, "Insufficient Funds", time.Now()); err != nil || !ok {
		t.Fatalf("finish: %v %v", ok, err)
	}
	a, _ := db.GetAutoTopUp(ctx, id, time.Now())
	if a.Enabled {
		t.Fatal("automatic top-up still on after a failed charge")
	}
	if c, _ := db.ClaimAutoTopUp(ctx, id, time.Now().Add(time.Hour)); c != nil {
		t.Fatal("charged again after a failure")
	}
}

func TestSetAutoTopUpRules(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tn := newTestTenant(t, db) // free, no card
	now := time.Now()
	if _, err := db.SetAutoTopUp(ctx, tn.ID, true, 500, 2000, 10000, now); !errors.Is(err, ErrAutoTopUpNoCard) {
		t.Fatalf("enable without card: %v", err)
	}
	if a, err := db.SetAutoTopUp(ctx, tn.ID, false, 500, 2000, 10000, now); err != nil || a.Enabled {
		t.Fatalf("saving while off must work: %+v %v", a, err)
	}
	for _, v := range [][3]int64{
		{50, 2000, 10000},       // trigger under $1
		{2000, 2000, 10000},     // trigger not below the amount
		{500, 900, 10000},       // amount under $10
		{500, 100_001, 500_000}, // amount over $1,000
		{500, 2000, 1999},       // cap under one top-up
		{500, 2000, 500_001},    // cap over $5,000
	} {
		if _, err := db.SetAutoTopUp(ctx, tn.ID, false, v[0], v[1], v[2], now); !errors.Is(err, ErrAutoTopUpInvalid) {
			t.Fatalf("%v accepted: %v", v, err)
		}
	}
	// Off by default for every tenant.
	other := newTestTenant(t, db)
	if a, _ := db.GetAutoTopUp(ctx, other.ID, now); a.Enabled {
		t.Fatal("automatic top-up is on by default")
	}
}
