package database

import (
	"context"
	"testing"
)

func TestMarkContentForgottenOnlyTouchesTerminalMessages(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant := newTestTenant(t, db)

	inFlight, err := db.InsertMessage(ctx, sampleNewMessage(t, tenant.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.MarkContentForgotten(ctx, inFlight.ID); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetMessage(ctx, tenant.ID, inFlight.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ContentPurgedAt != nil || got.Subject != "hello" || got.FromHeader == "" {
		t.Fatalf("in-flight message was forgotten: %+v", got)
	}
	if terminal, err := db.MessageIsTerminal(ctx, inFlight.ID); err != nil || terminal {
		t.Fatalf("MessageIsTerminal(in flight) = %v, %v; want false, nil", terminal, err)
	}

	for _, status := range []string{"delivered", "failed", "bounced", "suppressed"} {
		msg, err := db.InsertMessage(ctx, sampleNewMessage(t, tenant.ID))
		if err != nil {
			t.Fatal(err)
		}
		markMessageTerminal(t, db, msg.ID, status)
		if terminal, err := db.MessageIsTerminal(ctx, msg.ID); err != nil || !terminal {
			t.Fatalf("MessageIsTerminal(%s) = %v, %v; want true, nil", status, terminal, err)
		}
		if err := db.MarkContentForgotten(ctx, msg.ID); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetMessage(ctx, tenant.ID, msg.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.ContentPurgedAt == nil || got.Subject != "" || got.FromHeader != "" {
			t.Fatalf("%s message content not forgotten: %+v", status, got)
		}
		if got.MailFrom != "<alice@example.com>" || got.MessageIDHeader == "" {
			t.Fatalf("%s receipt fields lost: %+v", status, got)
		}
		first := *got.ContentPurgedAt
		// A second mark is a no-op: the first timestamp stays.
		if err := db.MarkContentForgotten(ctx, msg.ID); err != nil {
			t.Fatal(err)
		}
		again, err := db.GetMessage(ctx, tenant.ID, msg.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !again.ContentPurgedAt.Equal(first) {
			t.Fatalf("%s content_purged_at changed on repeat mark", status)
		}
	}
}

func TestListUnforgottenMessagesReturnsOnlyTerminalUnforgotten(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant := newTestTenant(t, db)

	inFlight, err := db.InsertMessage(ctx, sampleNewMessage(t, tenant.ID))
	if err != nil {
		t.Fatal(err)
	}
	pending, err := db.InsertMessage(ctx, sampleNewMessage(t, tenant.ID))
	if err != nil {
		t.Fatal(err)
	}
	done, err := db.InsertMessage(ctx, sampleNewMessage(t, tenant.ID))
	if err != nil {
		t.Fatal(err)
	}
	markMessageTerminal(t, db, pending.ID, "delivered")
	markMessageTerminal(t, db, done.ID, "failed")
	if err := db.MarkContentForgotten(ctx, done.ID); err != nil {
		t.Fatal(err)
	}

	ids, err := db.ListUnforgottenMessages(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != pending.ID {
		t.Fatalf("ListUnforgottenMessages = %v; want only %s (in flight %s, forgotten %s excluded)", ids, pending.ID, inFlight.ID, done.ID)
	}
	if _, err := db.ListUnforgottenMessages(ctx, 0); err == nil {
		t.Fatal("limit 0 accepted")
	}
	if _, err := db.MessageIsTerminal(ctx, "00000000000000000000000000"); err == nil {
		t.Fatal("MessageIsTerminal on unknown id returned no error")
	}
}
