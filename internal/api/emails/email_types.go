package emails

import (
	"encoding/base64"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/emailtemplate"
	"github.com/Ferousco-dev/mailx/internal/outbound"
)

const (
	defaultMaxRecipients = 50
	maxSubjectLen        = 500
	MaxBodyLen           = 2 << 20 // 2 MiB per body part
)

// sendEmailRequest is POST /v1/emails' exact wire schema. Unknown JSON
// fields are rejected (see handler's DisallowUnknownFields) rather than
// silently ignored — a client relying on a field MailX doesn't implement
// (attachments, tags, custom headers: all explicitly deferred, see the
// v0.18 report) gets a clear 422, not a silently-dropped feature.
type sendEmailRequest struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Cc      []string `json:"cc"`
	Bcc     []string `json:"bcc"`
	ReplyTo string   `json:"reply_to"`
	Subject string   `json:"subject"`
	HTML    string   `json:"html"`
	Text    string   `json:"text"`
	// TemplateID and Variables (v0.33) are an alternative to subject/html/text:
	// mutually exclusive with them, never combined (see validate below).
	TemplateID  string            `json:"template_id"`
	Variables   map[string]string `json:"variables"`
	ScheduledAt *string           `json:"scheduled_at"` // RFC 3339; nil/absent = send now
	TrackOpens  bool              `json:"track_opens"`
	TrackClicks bool              `json:"track_clicks"`
	// Unsubscribe adds RFC 8058 one-click List-Unsubscribe headers when true.
	Unsubscribe       bool                  `json:"unsubscribe,omitempty"`
	UnsubscribeMailto string                `json:"unsubscribe_mailto,omitempty"`
	Attachments       []AttachmentInput     `json:"attachments,omitempty"`
	Headers           map[string]string     `json:"headers,omitempty"`
	Tags              []database.MessageTag `json:"tags,omitempty"`
	TopicID           string                `json:"topic_id,omitempty"`

	// Internal-only fields populated by SMTP submission (never decoded from JSON).
	envelopeRecipients []string
	attachments        []outbound.Attachment
}

func (req sendEmailRequest) validate(now time.Time, maxRecipients int) (scheduledAt time.Time, err *httpx.APIError) {
	if strings.TrimSpace(req.From) == "" {
		return time.Time{}, httpx.NewError(httpx.ErrValidation, "missing_from", "from is required")
	}
	if len(req.envelopeRecipients) > 0 {
		if len(req.envelopeRecipients) > maxRecipients {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "too_many_recipients", fmt.Sprintf("a message may address at most %d recipients, got %d", maxRecipients, len(req.envelopeRecipients)))
		}
	} else {
		if len(req.To) == 0 {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "missing_recipient", "at least one 'to' recipient is required")
		}
		total := len(req.To) + len(req.Cc) + len(req.Bcc)
		if total > maxRecipients {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "too_many_recipients", fmt.Sprintf("a message may address at most %d recipients across to/cc/bcc, got %d", maxRecipients, total))
		}
	}
	if req.TemplateID != "" {
		if req.Subject != "" || req.HTML != "" || req.Text != "" {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "template_and_content_conflict", "template_id cannot be combined with subject, html, or text")
		}
		if err := emailtemplate.ValidateVariables(req.Variables); err != nil {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "invalid_variables", err.Error())
		}
	} else {
		if len(req.Variables) > 0 {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "variables_without_template", "variables requires template_id")
		}
		if len(req.Subject) > maxSubjectLen {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "subject_too_long", fmt.Sprintf("subject must be at most %d characters", maxSubjectLen))
		}
		if len(req.HTML) > MaxBodyLen || len(req.Text) > MaxBodyLen {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "body_too_large", fmt.Sprintf("html/text body must each be at most %d bytes", MaxBodyLen))
		}
		if strings.TrimSpace(req.HTML) == "" && strings.TrimSpace(req.Text) == "" && len(req.attachments) == 0 && len(req.Attachments) == 0 {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "missing_body", "at least one of html or text is required")
		}
	}
	if len(req.Headers) > 0 {
		if err := outbound.ValidateCustomHeaders(req.Headers); err != nil {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "invalid_headers", err.Error())
		}
	}
	if req.Unsubscribe && len(req.To)+len(req.Cc)+len(req.Bcc) > 1 {
		// One List-Unsubscribe link is shared by every copy of the message,
		// so with several recipients a click would unsubscribe the wrong one.
		return time.Time{}, httpx.NewError(httpx.ErrValidation, "unsubscribe_single_recipient", "unsubscribe works only on emails with one recipient")
	}
	if req.UnsubscribeMailto != "" {
		if !req.Unsubscribe {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "invalid_unsubscribe_mailto", "unsubscribe_mailto requires unsubscribe: true")
		}
		if _, ok := normalizeUnsubscribeMailto(req.UnsubscribeMailto); !ok {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "invalid_unsubscribe_mailto", "unsubscribe_mailto must be one email address")
		}
	}
	if len(req.Tags) > 0 {
		if err := database.ValidateMessageTags(req.Tags); err != nil {
			return time.Time{}, httpx.NewError(httpx.ErrValidation, "invalid_tags", err.Error())
		}
	}
	t, perr := httpx.ParseSendAt(req.ScheduledAt, now)
	if perr != nil {
		perr.Code = "invalid_scheduled_at"
		perr.Message = strings.Replace(perr.Message, "send_at", "scheduled_at", 1)
		return time.Time{}, perr
	}
	if t == nil {
		return time.Time{}, nil
	}
	return *t, nil
}

// Email is the public resource. html/text are populated only by GET
// /v1/emails/{id} — the list endpoint omits both (see report's
// "Public Email schema" section) to keep listing cheap, since answering
// it would otherwise require re-reading and re-parsing raw MIME from
// FileStore for every row.
type Email struct {
	ID          string                `json:"id"`
	From        string                `json:"from"`
	To          []string              `json:"to"`
	Cc          []string              `json:"cc,omitempty"`
	Bcc         []string              `json:"bcc,omitempty"`
	ReplyTo     string                `json:"reply_to,omitempty"`
	Subject     string                `json:"subject"`
	HTML        *string               `json:"html,omitempty"`
	Text        *string               `json:"text,omitempty"`
	Attachments []EmailAttachment     `json:"attachments,omitempty"`
	Tags        []database.MessageTag `json:"tags,omitempty"`
	Status      string                `json:"status"`
	CreatedAt   time.Time             `json:"created_at"`
	QueuedAt    *time.Time            `json:"queued_at,omitempty"`
	DeliveredAt *time.Time            `json:"delivered_at,omitempty"`
	// ContentDeleted is true once the message reached a terminal status and
	// its content (body, subject, From header) was deleted (v0.48). What is
	// left is the delivery receipt.
	ContentDeleted bool `json:"content_deleted"`
}

// emailFromRow builds the public resource from a database.Message plus its
// recipients; header_kind (the role explicitly submitted at send time)
// sorts each address into to/cc/bcc — an address with no header_kind (a
// hidden envelope-only recipient from the legacy SMTP path) is omitted
// here, since the public API has no role to report it under.
func emailFromRow(msg database.Message, recipients []database.Recipient) Email {
	e := Email{
		ID:             msg.ID,
		From:           msg.FromHeader,
		Subject:        msg.Subject,
		Status:         string(msg.Status),
		CreatedAt:      msg.CreatedAt,
		QueuedAt:       msg.QueuedAt,
		DeliveredAt:    msg.DeliveredAt,
		ContentDeleted: msg.ContentPurgedAt != nil,
	}
	if e.From == "" {
		// The envelope sender is stored as "<addr>"; show the bare address,
		// the same shape as to/cc/bcc below.
		e.From = strings.TrimPrefix(strings.TrimSuffix(msg.MailFrom, ">"), "<")
	}
	for _, r := range recipients {
		if r.HeaderKind == nil {
			continue
		}
		addr := strings.TrimPrefix(strings.TrimSuffix(r.Address, ">"), "<")
		switch *r.HeaderKind {
		case "to":
			e.To = append(e.To, addr)
		case "cc":
			e.Cc = append(e.Cc, addr)
		case "bcc":
			e.Bcc = append(e.Bcc, addr)
		}
	}
	return e
}

type EmailList struct {
	Data       []Email `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

// encodeCursor/decodeCursor make database.MessageCursor opaque to
// clients: they must treat it as a token, not parse it. Base64 (not
// encryption/signing) is enough here since the cursor only reveals a
// timestamp+id already visible in the very same response's rows.
func encodeCursor(c database.MessageCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(token string) (database.MessageCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return database.MessageCursor{}, err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return database.MessageCursor{}, fmt.Errorf("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return database.MessageCursor{}, err
	}
	return database.MessageCursor{CreatedAt: t, ID: parts[1]}, nil
}

// normalizeUnsubscribeMailto accepts "addr" or "mailto:addr" for a single
// plain address and returns "mailto:addr".
func normalizeUnsubscribeMailto(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if len(v) >= 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	if v == "" || len(v) > 254 || strings.ContainsAny(v, "<>,;?& \t\r\n\x00") {
		return "", false
	}
	a, err := mail.ParseAddress(v)
	if err != nil || a.Name != "" || a.Address != v {
		return "", false
	}
	return "mailto:" + v, true
}
