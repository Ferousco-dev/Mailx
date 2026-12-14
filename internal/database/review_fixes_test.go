package database

import (
	"context"
	"testing"
)

func TestTopicOptOutIsEnforcedAtDelivery(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "topic-delivery")
	if err != nil {
		t.Fatal(err)
	}
	topic, err := db.CreateTopic(ctx, tenant.ID, "newsletter", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UnsubscribeFromTopic(ctx, tenant.ID, topic.ID, "a@example.com"); err != nil {
		t.Fatal(err)
	}
	in := sampleNewMessage(t, tenant.ID)
	in.TopicID = topic.ID
	msg, err := db.InsertMessage(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.SuppressedForMessage(ctx, msg.ID, []string{"a@example.com", "b@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !got["a@example.com"] || got["b@example.com"] {
		t.Fatalf("suppressed = %v, want only a@example.com", got)
	}
	// A message without the topic is not affected by the topic opt-out.
	other, err := db.InsertMessage(ctx, sampleNewMessage(t, tenant.ID))
	if err != nil {
		t.Fatal(err)
	}
	got, err = db.SuppressedForMessage(ctx, other.ID, []string{"a@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if got["a@example.com"] {
		t.Fatal("topic opt-out leaked to a message sent without that topic")
	}
}

func TestUnsubscribeFromDeletedTopicDoesNotSuppressEverything(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "topic-deleted")
	if err != nil {
		t.Fatal(err)
	}
	topic, err := db.CreateTopic(ctx, tenant.ID, "news", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteTopic(ctx, tenant.ID, topic.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordUnsubscribe(ctx, tenant.ID, "", "a@example.com", topic.ID); err != nil {
		t.Fatal(err)
	}
	got, err := db.SuppressedForTenant(ctx, tenant.ID, []string{"a@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if got["a@example.com"] {
		t.Fatal("unsubscribing from a deleted topic suppressed the address for every email")
	}
}

func TestTestModeGivesEachRecipientItsOwnOutcome(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant, err := db.CreateTenant(ctx, "testmode-mixed")
	if err != nil {
		t.Fatal(err)
	}
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertMessage(ctx, NewMessage{
		ID: id, TenantID: tenant.ID, MailFrom: "<a@example.com>", MessageIDHeader: "<" + id + "@mailx.local>",
		Recipients: []RecipientInput{{Address: "<bounced@test.mailx.dev>"}, {Address: "<delivered@test.mailx.dev>"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordTestOutcomes(ctx, id, []TestOutcome{
		{Recipient: "bounced@test.mailx.dev", Outcome: "bounced"},
		{Recipient: "delivered@test.mailx.dev", Outcome: "delivered"},
	}); err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	rows, err := db.pool.Query(ctx, `SELECT address, status FROM recipients WHERE message_id = $1`, id)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a, s string
		if err := rows.Scan(&a, &s); err != nil {
			t.Fatal(err)
		}
		status[a] = s
	}
	rows.Close()
	if status["<bounced@test.mailx.dev>"] != "failed" || status["<delivered@test.mailx.dev>"] != "delivered" {
		t.Fatalf("recipient statuses = %v", status)
	}
	if m, _ := db.GetMessage(ctx, tenant.ID, id); m.Status != StatusDelivered {
		t.Fatalf("message status = %s, want delivered", m.Status)
	}
}

func TestTagNamesCannotContainColon(t *testing.T) {
	if err := ValidateMessageTags([]MessageTag{{Name: "env:prod", Value: "x"}}); err == nil {
		t.Fatal("tag name with ':' accepted, but the list filter could never match it")
	}
	if err := ValidateMessageTags([]MessageTag{{Name: "env", Value: "a "}}); err == nil {
		t.Fatal("tag value with a trailing space accepted")
	}
	if err := ValidateMessageTags([]MessageTag{{Name: "env", Value: "eu:prod"}}); err != nil {
		t.Fatalf("':' in a value rejected: %v", err)
	}
}
