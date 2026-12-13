// Package client is the developer CLI's small HTTP client for the MailX v1
// API. It uses only the standard library.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// maxResponse caps how much of a response the CLI will read.
const maxResponse = 4 << 20

// Client talks to one MailX server with one API key.
type Client struct {
	BaseURL string
	Key     string
	HTTP    *http.Client
	// UserAgent identifies the CLI version to the server.
	UserAgent string
}

// New returns a client with a 30 second request timeout.
func New(baseURL, key, userAgent string) *Client {
	return &Client{BaseURL: baseURL, Key: key, UserAgent: userAgent, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// APIError is the server's error body, plus the HTTP status.
type APIError struct {
	Status    int
	Type      string `json:"type"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if e.RequestID != "" {
		return fmt.Sprintf("%s (%s, request %s)", msg, e.Code, e.RequestID)
	}
	if e.Code != "" {
		return fmt.Sprintf("%s (%s)", msg, e.Code)
	}
	return msg
}

// IsStatus reports whether err is an API error with this HTTP status.
func IsStatus(err error, status int) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == status
}

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body any, header map[string]string, out any) error {
	u := c.BaseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode >= 300 {
		ae := &APIError{Status: resp.StatusCode}
		var wrap struct {
			Error *APIError `json:"error"`
		}
		wrap.Error = ae
		_ = json.Unmarshal(raw, &wrap)
		return ae
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("unexpected response from server: %w", err)
	}
	return nil
}

// Email is the API's email receipt.
type Email struct {
	ID             string     `json:"id"`
	From           string     `json:"from"`
	To             []string   `json:"to"`
	Subject        string     `json:"subject"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	DeliveredAt    *time.Time `json:"delivered_at,omitempty"`
	ContentDeleted bool       `json:"content_deleted"`
}

// Attachment is a base64-encoded file uploaded on POST /v1/emails.
type Attachment struct {
	Filename    string `json:"filename"`
	Content     string `json:"content"`
	ContentType string `json:"content_type,omitempty"`
	ContentID   string `json:"content_id,omitempty"`
}

// Tag is a key/value label attached to an email.
type Tag struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// SendRequest is the body of POST /v1/emails.
type SendRequest struct {
	From        string            `json:"from"`
	To          []string          `json:"to"`
	Cc          []string          `json:"cc,omitempty"`
	Bcc         []string          `json:"bcc,omitempty"`
	ReplyTo     string            `json:"reply_to,omitempty"`
	Subject     string            `json:"subject,omitempty"`
	HTML        string            `json:"html,omitempty"`
	Text        string            `json:"text,omitempty"`
	Attachments []Attachment      `json:"attachments,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Tags        []Tag             `json:"tags,omitempty"`
}

// NewIdempotencyKey returns a random key so a retried send is not sent twice.
func NewIdempotencyKey() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "cli-" + hex.EncodeToString(b[:])
}

// Send submits one email. idemKey makes a retry safe.
func (c *Client) Send(ctx context.Context, r SendRequest, idemKey string) (Email, error) {
	var e Email
	err := c.do(ctx, http.MethodPost, "/v1/emails", nil, r, map[string]string{"Idempotency-Key": idemKey}, &e)
	return e, err
}

// EmailPage is one page of GET /v1/emails.
type EmailPage struct {
	Data       []Email `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

// ListEmails returns the newest emails first.
func (c *Client) ListEmails(ctx context.Context, limit int, cursor string) (EmailPage, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var p EmailPage
	err := c.do(ctx, http.MethodGet, "/v1/emails", q, nil, nil, &p)
	return p, err
}

// Event is one entry of the event log.
type Event struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
	Data      struct {
		EmailID string `json:"email_id"`
	} `json:"data"`
}

// EventPage is one page of GET /v1/events (newest first).
type EventPage struct {
	Data       []Event `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

// ListEvents returns events newest first; cursor moves back in time.
func (c *Client) ListEvents(ctx context.Context, limit int, cursor string) (EventPage, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var p EventPage
	err := c.do(ctx, http.MethodGet, "/v1/events", q, nil, nil, &p)
	return p, err
}

// DNSRecord is one record the developer must publish.
type DNSRecord struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Domain is a sending domain.
type Domain struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	OwnershipState string      `json:"ownership_state"`
	Records        []DNSRecord `json:"records"`
	VerifiedAt     *time.Time  `json:"verified_at,omitempty"`
}

// AddDomain registers a domain and returns the records to publish.
func (c *Client) AddDomain(ctx context.Context, name string) (Domain, error) {
	var d Domain
	err := c.do(ctx, http.MethodPost, "/v1/domains", nil, map[string]string{"name": name}, nil, &d)
	return d, err
}

// ListDomains returns every domain, following pages.
// Usage is the account's balance and today's sending allowance.
type Usage struct {
	Metered       bool   `json:"metered"`
	Plan          string `json:"plan"`
	CreditEmails  int64  `json:"credit_emails"`
	UsedToday     int64  `json:"used_today"`
	FreeDaily     int64  `json:"free_daily"`
	FreeLeftToday int64  `json:"free_left_today"`
	DailyCap      int64  `json:"daily_cap"`
}

// GetUsage calls GET /v1/usage.
func (c *Client) GetUsage(ctx context.Context) (Usage, error) {
	var u Usage
	err := c.do(ctx, http.MethodGet, "/v1/usage", nil, nil, nil, &u)
	return u, err
}

func (c *Client) ListDomains(ctx context.Context) ([]Domain, error) {
	var all []Domain
	cursor := ""
	for range 100 {
		q := url.Values{"limit": {"100"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var p struct {
			Data       []Domain `json:"data"`
			NextCursor *string  `json:"next_cursor"`
		}
		if err := c.do(ctx, http.MethodGet, "/v1/domains", q, nil, nil, &p); err != nil {
			return nil, err
		}
		all = append(all, p.Data...)
		if p.NextCursor == nil || *p.NextCursor == "" {
			return all, nil
		}
		cursor = *p.NextCursor
	}
	return nil, fmt.Errorf("more than %d domains; the CLI stops listing there", len(all))
}

// VerifyDomain asks the server to check the domain's DNS now.
func (c *Client) VerifyDomain(ctx context.Context, id string) (Domain, error) {
	var d Domain
	err := c.do(ctx, http.MethodPost, "/v1/domains/"+url.PathEscape(id)+"/verify", nil, nil, nil, &d)
	return d, err
}

// LoginStart is a browser login the server has opened for this computer.
type LoginStart struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// LoginResult is what the CLI collects once the person approves.
type LoginResult struct {
	APIKey     string `json:"api_key"`
	TenantID   string `json:"tenant_id"`
	TenantName string `json:"tenant_name"`
}

// StartLogin opens a browser login. It needs no key.
func (c *Client) StartLogin(ctx context.Context, clientName string) (LoginStart, error) {
	var out LoginStart
	err := c.do(ctx, http.MethodPost, "/v1/cli/login", nil, map[string]string{"client_name": clientName}, nil, &out)
	return out, err
}

// PollLogin asks whether the login was approved. While it waits the error
// is an *APIError with Code authorization_pending or slow_down.
func (c *Client) PollLogin(ctx context.Context, deviceCode string) (LoginResult, error) {
	var out LoginResult
	err := c.do(ctx, http.MethodPost, "/v1/cli/login/token", nil, map[string]string{"device_code": deviceCode}, nil, &out)
	return out, err
}

// Logout revokes the client's API key on the server.
func (c *Client) Logout(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/cli/logout", nil, nil, nil, nil)
}

// ErrorCode is the API error code in err, or "".
func ErrorCode(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}
