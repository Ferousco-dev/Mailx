package tracking

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	KindOpen        = "open"
	KindClick       = "click"
	KindUnsubscribe = "unsubscribe"

	// DefaultTokenTTL bounds how long a signed tracking token stays valid.
	DefaultTokenTTL = 30 * 24 * time.Hour
	// DefaultUnsubscribeTTL keeps one-click unsubscribe links valid for 90 days.
	DefaultUnsubscribeTTL = 90 * 24 * time.Hour
)

type Payload struct {
	Kind      string `json:"k,omitempty"`
	TenantID  string `json:"t"`
	MessageID string `json:"m"`
	Recipient string `json:"r"`
	URL       string `json:"u,omitempty"`
	TopicID   string `json:"tp,omitempty"`
	ExpiresAt int64  `json:"e,omitempty"`
}

var ErrInvalidToken = errors.New("tracking: invalid token")

func Sign(secret []byte, p Payload) (string, error) {
	body, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding.EncodeToString(body)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return enc + "." + sig, nil
}

// Verify validates the token signature and expiry at time.Now().
func Verify(secret []byte, token string) (Payload, error) {
	return VerifyAt(secret, token, "", time.Now())
}

// VerifyAt validates the token signature, optional expectedKind (KindOpen or
// KindClick), and optional ExpiresAt against now.
func VerifyAt(secret []byte, token, expectedKind string, now time.Time) (Payload, error) {
	enc, sig, ok := strings.Cut(token, ".")
	if !ok || enc == "" || sig == "" {
		return Payload{}, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(enc))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return Payload{}, ErrInvalidToken
	}
	body, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return Payload{}, ErrInvalidToken
	}
	var p Payload
	if err := json.Unmarshal(body, &p); err != nil {
		return Payload{}, ErrInvalidToken
	}
	if p.TenantID == "" || p.MessageID == "" {
		return Payload{}, ErrInvalidToken
	}
	if p.ExpiresAt > 0 && now.Unix() > p.ExpiresAt {
		return Payload{}, ErrInvalidToken
	}
	switch expectedKind {
	case "":
	case KindOpen:
		// Reject click tokens on the open endpoint (including legacy tokens with URL set).
		if p.Kind == KindClick || p.URL != "" || (p.Kind != "" && p.Kind != KindOpen) {
			return Payload{}, ErrInvalidToken
		}
	case KindClick:
		if p.URL == "" || (p.Kind != "" && p.Kind != KindClick) {
			return Payload{}, ErrInvalidToken
		}
	case KindUnsubscribe:
		if p.Kind != KindUnsubscribe || p.Recipient == "" {
			return Payload{}, ErrInvalidToken
		}
	default:
		return Payload{}, ErrInvalidToken
	}
	return p, nil
}
