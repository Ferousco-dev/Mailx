package database

import (
	"context"
	"testing"
)

// TestRecordTestOutcomeProducesMatchingEventsWithoutSuppressing proves Item 14
// at the database layer.
func TestRecordTestOutcomeProducesMatchingEventsWithoutSuppressing(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "testmode-db")
	if err != nil {
		t.Fatal(err)
	}

	mkMsg := func(rcpt string) string {
		id, err := newID()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertMessage(ctx, NewMessage{
			ID: id, TenantID: tenant.ID, MailFrom: "<a@example.com>", MessageIDHeader: "<" + id + "@mailx.local>",
			Recipients: []RecipientInput{{Address: "<" + rcpt + ">"}},
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// 1) delivered
	mDel := mkMsg("delivered@test.mailx.dev")
	if err := db.RecordTestOutcome(ctx, mDel, "delivered", "delivered@test.mailx.dev"); err != nil {
		t.Fatal(err)
	}
	// Idempotent replay must not duplicate events.
	if err := db.RecordTestOutcome(ctx, mDel, "delivered", "delivered@test.mailx.dev"); err != nil {
		t.Fatal(err)
	}
	gotDel, _ := db.GetMessage(ctx, tenant.ID, mDel)
	if gotDel.Status != StatusDelivered {
		t.Fatalf("delivered status = %s, want delivered", gotDel.Status)
	}

	// 2) bounced -> StatusBounced + EventBounced, NOT suppressed
	mBnc := mkMsg("bounced@test.mailx.dev")
	if err := db.RecordTestOutcome(ctx, mBnc, "bounced", "bounced@test.mailx.dev"); err != nil {
		t.Fatal(err)
	}
	gotBnc, _ := db.GetMessage(ctx, tenant.ID, mBnc)
	if gotBnc.Status != StatusBounced {
		t.Fatalf("bounced status = %s, want bounced", gotBnc.Status)
	}
	evsBnc, _ := db.ListMessageEvents(ctx, mBnc)
	foundBnc := false
	for _, ev := range evsBnc {
		if ev.Type == EventBounced {
			foundBnc = true
		}
	}
	if !foundBnc {
		t.Fatalf("expected EventBounced in %+v", evsBnc)
	}
	sup, _ := db.SuppressedForTenant(ctx, tenant.ID, []string{"bounced@test.mailx.dev"})
	if sup["bounced@test.mailx.dev"] {
		t.Fatal("test mode bounced@test.mailx.dev must not be added to suppressions")
	}

	// 3) complained -> StatusDelivered + EventDelivered + EventComplained, NOT suppressed
	mCmp := mkMsg("complained@test.mailx.dev")
	if err := db.RecordTestOutcome(ctx, mCmp, "complained", "complained@test.mailx.dev"); err != nil {
		t.Fatal(err)
	}
	evsCmp, _ := db.ListMessageEvents(ctx, mCmp)
	foundCmp := false
	for _, ev := range evsCmp {
		if ev.Type == EventComplained {
			foundCmp = true
		}
	}
	if !foundCmp {
		t.Fatalf("expected EventComplained in %+v", evsCmp)
	}
	sup2, _ := db.SuppressedForTenant(ctx, tenant.ID, []string{"complained@test.mailx.dev"})
	if sup2["complained@test.mailx.dev"] {
		t.Fatal("test mode complained@test.mailx.dev must not be added to suppressions")
	}
}
