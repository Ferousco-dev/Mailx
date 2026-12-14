package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/emails"
	"github.com/Ferousco-dev/mailx/internal/auth"
	"github.com/Ferousco-dev/mailx/internal/storage"
	"github.com/Ferousco-dev/mailx/internal/webhook"
)

// TestEmailTagsStoreFilterAndWebhookInclusion proves Item 13.
func TestEmailTagsStoreFilterAndWebhookInclusion(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tenant := newTestTenant(t, db)
	verifyTestDomain(t, db, tenant.ID, "example.com")
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(db, nil)
	gen, _, err := authSvc.Create(ctx, tenant.ID, "k", []string{
		string(auth.ScopeEmailsSend), string(auth.ScopeEmailsRead), string(auth.ScopeWebhooksWrite),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := authInjector{next: newMux(emails.NewEmailHandler(db, store), authSvc, func() error { return nil }), token: gen.Raw}

	// Subscribe to email.queued so we can verify tags appear in the webhook payload.
	wRec := doRaw(t, mux, "POST", "/v1/webhooks", "application/json", []byte(`{"url":"https://93.184.216.34/tags","events":["email.queued"]}`))
	if wRec.Code != http.StatusCreated {
		t.Fatalf("create webhook = %d %s", wRec.Code, wRec.Body.String())
	}

	// Send tagged email A and differently-tagged email B.
	recA := doRaw(t, mux, "POST", "/v1/emails", "application/json", []byte(`{
		"from":"a@example.com","to":["u1@dest.example"],"subject":"Receipt","text":"ok",
		"tags":[{"name":"category","value":"receipt"},{"name":"env","value":"prod"}]
	}`))
	if recA.Code != http.StatusAccepted {
		t.Fatalf("send A = %d %s", recA.Code, recA.Body.String())
	}
	var emailA emails.Email
	_ = json.Unmarshal(recA.Body.Bytes(), &emailA)
	if len(emailA.Tags) != 2 {
		t.Fatalf("accepted A tags = %+v, want 2", emailA.Tags)
	}

	recB := doRaw(t, mux, "POST", "/v1/emails", "application/json", []byte(`{
		"from":"a@example.com","to":["u2@dest.example"],"subject":"News","text":"ok",
		"tags":[{"name":"category","value":"newsletter"}]
	}`))
	if recB.Code != http.StatusAccepted {
		t.Fatalf("send B = %d %s", recB.Code, recB.Body.String())
	}

	// GET /v1/emails/{id} returns tags.
	getA := doRaw(t, mux, "GET", "/v1/emails/"+emailA.ID, "", nil)
	if getA.Code != http.StatusOK {
		t.Fatalf("GET A = %d %s", getA.Code, getA.Body.String())
	}
	var loadedA emails.Email
	_ = json.Unmarshal(getA.Body.Bytes(), &loadedA)
	if len(loadedA.Tags) != 2 {
		t.Fatalf("GET A tags = %+v, want 2", loadedA.Tags)
	}

	// GET /v1/emails?tag=category:receipt returns ONLY email A.
	listRec := doRaw(t, mux, "GET", "/v1/emails?tag=category:receipt", "", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list filtered by tag = %d %s", listRec.Code, listRec.Body.String())
	}
	var listed emails.EmailList
	_ = json.Unmarshal(listRec.Body.Bytes(), &listed)
	if len(listed.Data) != 1 || listed.Data[0].ID != emailA.ID {
		t.Fatalf("tag filter returned %+v, want only %s", listed.Data, emailA.ID)
	}

	// Duplicate tag name rejected 422.
	dupRec := doRaw(t, mux, "POST", "/v1/emails", "application/json", []byte(`{
		"from":"a@example.com","to":["u@dest.example"],"subject":"s","text":"t",
		"tags":[{"name":"env","value":"a"},{"name":"ENV","value":"b"}]
	}`))
	if dupRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate tag = %d %s, want 422", dupRec.Code, dupRec.Body.String())
	}

	// Fan out and claim webhook delivery -> BuildRequest body MUST include data.tags.
	if _, err := db.FanOutWebhookEvents(ctx, 100); err != nil {
		t.Fatal(err)
	}
	claimed, err := db.ClaimWebhookDelivery(ctx, time.Now().UTC(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	wc := webhook.NewClient(webhook.URLPolicy{AllowPrivate: true})
	_, body, err := wc.BuildRequest(ctx, claimed, "whsec_test")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Data struct {
			Tags []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"tags"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Data.Tags) == 0 {
		t.Fatalf("webhook payload missing tags: %s", string(body))
	}
}
