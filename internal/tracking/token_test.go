package tracking

import (
	"testing"
	"time"
)

func TestSignVerifyRoundTrip(t *testing.T) {
	secret := []byte("s3cret")
	now := time.Now().UTC().Truncate(time.Second)
	p := Payload{Kind: KindClick, TenantID: "t1", MessageID: "m1", Recipient: "a@example.com", URL: "https://example.com/x", ExpiresAt: now.Add(time.Hour).Unix()}
	tok, err := Sign(secret, p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := VerifyAt(secret, tok, KindClick, now)
	if err != nil {
		t.Fatal(err)
	}
	if got != p {
		t.Fatalf("got %+v want %+v", got, p)
	}
	// Click token must be rejected as an open token.
	if _, err := VerifyAt(secret, tok, KindOpen, now); err == nil {
		t.Fatal("click token accepted on open kind")
	}
	// Expired token must be rejected.
	if _, err := VerifyAt(secret, tok, KindClick, now.Add(2*time.Hour)); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestVerifyRejectsTamperedToken(t *testing.T) {
	secret := []byte("s3cret")
	tok, _ := Sign(secret, Payload{TenantID: "t1", MessageID: "m1", Recipient: "a@example.com"})
	if _, err := Verify(secret, tok+"x"); err == nil {
		t.Fatal("expected rejection")
	}
}

func TestVerifyRejectsWrongSecret(t *testing.T) {
	tok, _ := Sign([]byte("s1"), Payload{TenantID: "t1", MessageID: "m1", Recipient: "a@example.com"})
	if _, err := Verify([]byte("s2"), tok); err == nil {
		t.Fatal("expected rejection")
	}
}

func TestVerifyRejectsMalformed(t *testing.T) {
	for _, bad := range []string{"", "noseparator", ".", "a.", ".b"} {
		if _, err := Verify([]byte("s"), bad); err == nil {
			t.Fatalf("expected rejection for %q", bad)
		}
	}
}
