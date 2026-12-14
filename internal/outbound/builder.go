// Package outbound builds RFC 5322/2045 outbound MIME messages from
// structured input (the reverse of internal/mail's parser, which only
// reads raw MIME MailX already received). It is the API's only path from
// a SendEmail request to bytes that internal/storage and the delivery
// pipeline already know how to handle.
package outbound

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	MaxCustomHeaders     = 25
	MaxCustomHeaderName  = 128
	MaxCustomHeaderValue = 1000
)

// blockedCustomHeaders are headers MailX controls itself for envelope,
// routing, MIME framing, DKIM, or RFC 8058 compliance. Callers cannot override
// them via custom headers (Audit / Item 12).
var blockedCustomHeaders = map[string]bool{
	"from":                       true,
	"to":                         true,
	"cc":                         true,
	"bcc":                        true,
	"sender":                     true,
	"subject":                    true,
	"date":                       true,
	"message-id":                 true,
	"mime-version":               true,
	"content-type":               true,
	"content-transfer-encoding":  true,
	"content-disposition":        true,
	"content-id":                 true,
	"dkim-signature":             true,
	"domainkey-signature":        true,
	"arc-seal":                   true,
	"arc-message-signature":      true,
	"arc-authentication-results": true,
	"authentication-results":     true,
	"received":                   true,
	"received-spf":               true,
	"return-path":                true,
	"delivered-to":               true,
	"reply-to":                   true,
	"list-unsubscribe":           true,
	"list-unsubscribe-post":      true,
	"resent-from":                true,
	"resent-to":                  true,
	"resent-cc":                  true,
	"resent-bcc":                 true,
	"resent-sender":              true,
	"resent-date":                true,
	"resent-message-id":          true,
}

// ValidateCustomHeaders validates caller-supplied headers against RFC 5322
// field-name syntax, control-character injection, size caps, and MailX's
// reserved-header blocklist. In-Reply-To and References are allowed for reply
// threading.
func ValidateCustomHeaders(headers map[string]string) error {
	if len(headers) > MaxCustomHeaders {
		return fmt.Errorf("outbound: at most %d custom headers are allowed", MaxCustomHeaders)
	}
	seenLower := make(map[string]bool, len(headers))
	for name, val := range headers {
		if len(name) == 0 || len(name) > MaxCustomHeaderName {
			return fmt.Errorf("outbound: invalid header name %q", name)
		}
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c < 33 || c > 126 || c == ':' {
				return fmt.Errorf("outbound: invalid character in header name %q", name)
			}
		}
		lower := strings.ToLower(name)
		if blockedCustomHeaders[lower] {
			return fmt.Errorf("outbound: header %q cannot be set as a custom header", name)
		}
		if seenLower[lower] {
			return fmt.Errorf("outbound: duplicate custom header %q", name)
		}
		seenLower[lower] = true
		if len(val) > MaxCustomHeaderValue {
			return fmt.Errorf("outbound: header %q value exceeds %d bytes", name, MaxCustomHeaderValue)
		}
		for i := 0; i < len(val); i++ {
			if c := val[i]; (c < 0x20 && c != '\t') || c == 0x7f {
				return fmt.Errorf("outbound: header %q contains a forbidden control character", name)
			}
		}
		// Header lines are never folded, so the whole encoded line must fit
		// the RFC 5322 limit of 998 characters.
		if len(name)+2+len(encodeHeaderValue(val)) > maxHeaderLine {
			return fmt.Errorf("outbound: header %q is too long", name)
		}
	}
	return nil
}

const maxHeaderLine = 998

var (
	ErrEmptyBody   = errors.New("outbound: message has neither text nor html body")
	ErrNoRecipient = errors.New("outbound: message has no recipients")
)

// Attachment is an optional binary or text attachment (or inline cid: part
// when ContentID is non-empty) to include in a built message.
type Attachment struct {
	Filename    string
	ContentType string
	Content     []byte
	ContentID   string // non-empty => inline part inside multipart/related
}

// Request is everything needed to build one outbound message. Bcc is part
// of the SMTP envelope but MUST NOT appear in the built headers.
//
// When EnvelopeRecipients is non-empty (SMTP submission), delivery routing
// uses EnvelopeRecipients strictly while To/Cc remain the visible RFC 5322
// headers (RFC 5321 §2.3.1/§3.6.3).
type Request struct {
	From                    string
	To                      []string
	Cc                      []string
	Bcc                     []string
	EnvelopeRecipients      []string
	ReplyTo                 string
	Subject                 string
	Text                    string
	HTML                    string
	Attachments             []Attachment
	Headers                 map[string]string // validated custom headers (e.g. X-Custom, In-Reply-To, References)
	MessageID               string            // e.g. "<hex@mailx.local>"; caller supplies so it can match the API's own email ID
	Date                    time.Time
	ListUnsubscribeURL      string // https/http one-click unsubscribe URL (RFC 2369/8058)
	ListUnsubscribeMailto   string // mailto: URI (RFC 2369)
	ListUnsubscribeOneClick bool   // emits List-Unsubscribe-Post: List-Unsubscribe=One-Click when URL is set
}

// Built is the result of Build: Raw is the complete CRLF message ready for
// SMTP DATA, and Envelope carries the true recipient list (To+Cc+Bcc) in
// the "<addr>" bracket form the rest of MailX already uses.
type Built struct {
	Raw      string
	From     string   // bracket-form envelope sender
	Envelope []string // bracket-form envelope recipients, To+Cc+Bcc
	To       []string // bracket-form, role-tagged (for durable recipient storage)
	Cc       []string
	Bcc      []string
}

// Build validates req and constructs an RFC-compliant message. Every
// user-controlled string is rejected outright if it contains CR, LF, or
// NUL — none of them may ever reach a raw header line unescaped.
func Build(req Request) (Built, error) {
	if err := rejectControlChars("from", req.From); err != nil {
		return Built{}, err
	}
	if err := rejectControlChars("reply_to", req.ReplyTo); err != nil {
		return Built{}, err
	}
	if err := rejectControlChars("subject", req.Subject); err != nil {
		return Built{}, err
	}
	if err := rejectControlChars("list_unsubscribe_url", req.ListUnsubscribeURL); err != nil {
		return Built{}, err
	}
	if err := rejectControlChars("list_unsubscribe_mailto", req.ListUnsubscribeMailto); err != nil {
		return Built{}, err
	}
	if err := ValidateCustomHeaders(req.Headers); err != nil {
		return Built{}, err
	}
	if strings.TrimSpace(req.Text) == "" && strings.TrimSpace(req.HTML) == "" && len(req.Attachments) == 0 {
		return Built{}, ErrEmptyBody
	}

	from, fromEnvelope, err := parseOneAddress("from", req.From)
	if err != nil {
		return Built{}, err
	}
	toHeader, toEnvelope, err := parseAddressList("to", req.To)
	if err != nil {
		return Built{}, err
	}
	ccHeader, ccEnvelope, err := parseAddressList("cc", req.Cc)
	if err != nil {
		return Built{}, err
	}
	// The returned header string is intentionally discarded: Bcc must
	// never be written to a header line.
	_, bccEnvelope, err := parseAddressList("bcc", req.Bcc)
	if err != nil {
		return Built{}, err
	}

	var envelope []string
	if len(req.EnvelopeRecipients) > 0 {
		_, envList, err := parseAddressList("envelope_recipients", req.EnvelopeRecipients)
		if err != nil {
			return Built{}, err
		}
		envelope = envList
		// Partition strictly the envelope recipients into To/Cc/Bcc roles for
		// storage so non-RCPT-TO header addresses are never delivered to.
		toSet := make(map[string]bool, len(toEnvelope))
		for _, a := range toEnvelope {
			toSet[strings.ToLower(a)] = true
		}
		ccSet := make(map[string]bool, len(ccEnvelope))
		for _, a := range ccEnvelope {
			ccSet[strings.ToLower(a)] = true
		}
		var envTo, envCc, envBcc []string
		for _, a := range envList {
			k := strings.ToLower(a)
			switch {
			case toSet[k]:
				envTo = append(envTo, a)
			case ccSet[k]:
				envCc = append(envCc, a)
			default:
				envBcc = append(envBcc, a)
			}
		}
		toEnvelope, ccEnvelope, bccEnvelope = envTo, envCc, envBcc
	} else {
		envelope = append(append(append([]string{}, toEnvelope...), ccEnvelope...), bccEnvelope...)
	}
	if len(envelope) == 0 {
		return Built{}, ErrNoRecipient
	}

	var replyTo string
	if strings.TrimSpace(req.ReplyTo) != "" {
		replyTo, _, err = parseOneAddress("reply_to", req.ReplyTo)
		if err != nil {
			return Built{}, err
		}
	}

	date := req.Date
	if date.IsZero() {
		date = time.Now().UTC()
	}

	var body bytes.Buffer
	topContentType, topEncoding, err := writeMessageBody(&body, req.Text, req.HTML, req.Attachments)
	if err != nil {
		return Built{}, err
	}

	var out strings.Builder
	writeHeader(&out, "From", from)
	if toHeader != "" {
		writeHeader(&out, "To", toHeader)
	}
	if ccHeader != "" {
		writeHeader(&out, "Cc", ccHeader)
	}
	if replyTo != "" {
		writeHeader(&out, "Reply-To", replyTo)
	}
	writeHeader(&out, "Subject", encodeHeaderValue(req.Subject))
	writeHeader(&out, "Date", date.Format(time.RFC1123Z))
	if req.MessageID != "" {
		writeHeader(&out, "Message-ID", req.MessageID)
	}
	if lu := buildListUnsubscribeHeader(req.ListUnsubscribeURL, req.ListUnsubscribeMailto); lu != "" {
		writeHeader(&out, "List-Unsubscribe", lu)
		if req.ListUnsubscribeOneClick && strings.TrimSpace(req.ListUnsubscribeURL) != "" {
			writeHeader(&out, "List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
		}
	}
	if len(req.Headers) > 0 {
		names := make([]string, 0, len(req.Headers))
		for k := range req.Headers {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			writeHeader(&out, k, encodeHeaderValue(req.Headers[k]))
		}
	}
	writeHeader(&out, "MIME-Version", "1.0")
	writeHeader(&out, "Content-Type", topContentType)
	if topEncoding != "" {
		writeHeader(&out, "Content-Transfer-Encoding", topEncoding)
	}
	out.WriteString("\r\n")
	out.WriteString(body.String())

	return Built{
		Raw: out.String(), From: fromEnvelope, Envelope: envelope,
		To: toEnvelope, Cc: ccEnvelope, Bcc: bccEnvelope,
	}, nil
}

func writeMessageBody(w *bytes.Buffer, text, html string, attachments []Attachment) (contentType, encoding string, err error) {
	var inline, regular []Attachment
	for _, att := range attachments {
		// Inline cid: parts only make sense next to an HTML body; without
		// one they would hide the text part, so send them as attachments.
		if strings.TrimSpace(att.ContentID) != "" && html != "" {
			inline = append(inline, att)
		} else {
			regular = append(regular, att)
		}
	}

	if len(regular) == 0 {
		return writeBodyWithInline(w, text, html, inline)
	}

	mixed := multipart.NewWriter(w)
	if text != "" || html != "" || len(inline) > 0 {
		var inner bytes.Buffer
		innerCT, innerEnc, err := writeBodyWithInline(&inner, text, html, inline)
		if err != nil {
			return "", "", err
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Type", strings.ReplaceAll(innerCT, "\r\n\t", " "))
		if innerEnc != "" {
			h.Set("Content-Transfer-Encoding", innerEnc)
		}
		part, err := mixed.CreatePart(h)
		if err != nil {
			return "", "", err
		}
		if _, err := part.Write(inner.Bytes()); err != nil {
			return "", "", err
		}
	}
	for _, att := range regular {
		if err := writeAttachmentPart(mixed, att, false); err != nil {
			return "", "", err
		}
	}
	if err := mixed.Close(); err != nil {
		return "", "", err
	}
	return fmt.Sprintf("multipart/mixed;\r\n\tboundary=%q", mixed.Boundary()), "", nil
}

func writeBodyWithInline(w *bytes.Buffer, text, html string, inline []Attachment) (contentType, encoding string, err error) {
	if len(inline) == 0 {
		boundary, err := writeBody(w, text, html)
		if err != nil {
			return "", "", err
		}
		if boundary != "" {
			return fmt.Sprintf("multipart/alternative;\r\n\tboundary=%q", boundary), "", nil
		}
		if html != "" {
			return "text/html; charset=utf-8", "base64", nil
		}
		return "text/plain; charset=utf-8", "base64", nil
	}
	// When both plain text and HTML/inline parts exist, emit
	// multipart/alternative { text/plain, multipart/related { text/html, inline... } }.
	if text != "" {
		alt := multipart.NewWriter(w)
		if err := writeAlternativePart(alt, "text/plain", text); err != nil {
			return "", "", err
		}
		var relBuf bytes.Buffer
		relBoundary, err := writeRelated(&relBuf, html, inline)
		if err != nil {
			return "", "", err
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Type", fmt.Sprintf("multipart/related; boundary=%q", relBoundary))
		part, err := alt.CreatePart(h)
		if err != nil {
			return "", "", err
		}
		if _, err := part.Write(relBuf.Bytes()); err != nil {
			return "", "", err
		}
		if err := alt.Close(); err != nil {
			return "", "", err
		}
		return fmt.Sprintf("multipart/alternative;\r\n\tboundary=%q", alt.Boundary()), "", nil
	}
	relBoundary, err := writeRelated(w, html, inline)
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("multipart/related;\r\n\tboundary=%q", relBoundary), "", nil
}

func writeRelated(w *bytes.Buffer, html string, inline []Attachment) (string, error) {
	rel := multipart.NewWriter(w)
	if html != "" {
		if err := writeAlternativePart(rel, "text/html", html); err != nil {
			return "", err
		}
	}
	for _, att := range inline {
		if err := writeAttachmentPart(rel, att, true); err != nil {
			return "", err
		}
	}
	if err := rel.Close(); err != nil {
		return "", err
	}
	return rel.Boundary(), nil
}

func writeAttachmentPart(mw *multipart.Writer, att Attachment, isInline bool) error {
	ct := strings.TrimSpace(att.ContentType)
	if ct == "" || strings.ContainsAny(ct, "\r\n\x00") {
		ct = "application/octet-stream"
	} else if mt, mparams, perr := mime.ParseMediaType(ct); perr == nil && mt != "" {
		ct = mt
		if cs := mparams["charset"]; cs != "" && strings.HasPrefix(mt, "text/") {
			if withCS := mime.FormatMediaType(mt, map[string]string{"charset": cs}); withCS != "" {
				ct = withCS
			}
		}
	} else {
		ct = "application/octet-stream"
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Type", ct)
	h.Set("Content-Transfer-Encoding", "base64")
	params := map[string]string{}
	if name := strings.TrimSpace(att.Filename); name != "" && !strings.ContainsAny(name, "\r\n\x00") {
		params["filename"] = name
	}
	dispKind := "attachment"
	if isInline {
		dispKind = "inline"
		cid := strings.Trim(strings.TrimSpace(att.ContentID), "<>")
		if cid != "" && !strings.ContainsAny(cid, "\r\n\x00<> ") {
			h.Set("Content-ID", "<"+cid+">")
		}
	}
	disp := mime.FormatMediaType(dispKind, params)
	if disp == "" {
		disp = dispKind
	}
	h.Set("Content-Disposition", disp)
	part, err := mw.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = part.Write([]byte(base64WrapBytes(att.Content)))
	return err
}

func base64WrapBytes(b []byte) string {
	enc := base64.StdEncoding.EncodeToString(b)
	var out strings.Builder
	for i := 0; i < len(enc); i += 76 {
		end := i + 76
		if end > len(enc) {
			end = len(enc)
		}
		out.WriteString(enc[i:end])
		out.WriteString("\r\n")
	}
	return out.String()
}

// writeBody writes either a single base64 body part (returns boundary "")
// or, when both Text and HTML are present, a multipart/alternative body
// and returns the boundary used in the Content-Type header.
func writeBody(w *bytes.Buffer, text, html string) (string, error) {
	if text != "" && html != "" {
		mw := multipart.NewWriter(w)
		if err := writeAlternativePart(mw, "text/plain", text); err != nil {
			return "", err
		}
		if err := writeAlternativePart(mw, "text/html", html); err != nil {
			return "", err
		}
		if err := mw.Close(); err != nil {
			return "", err
		}
		return mw.Boundary(), nil
	}
	content := text
	if html != "" {
		content = html
	}
	w.WriteString(base64Wrap(content))
	return "", nil
}

func writeAlternativePart(mw *multipart.Writer, contentType, content string) error {
	h := make(textproto.MIMEHeader)
	h.Set("Content-Type", contentType+"; charset=utf-8")
	h.Set("Content-Transfer-Encoding", "base64")
	w, err := mw.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = w.Write([]byte(base64Wrap(content)))
	return err
}

func buildListUnsubscribeHeader(unsubURL, unsubMailto string) string {
	var parts []string
	if u := strings.TrimSpace(unsubURL); u != "" {
		parts = append(parts, "<"+u+">")
	}
	if m := strings.TrimSpace(unsubMailto); m != "" {
		if !strings.HasPrefix(strings.ToLower(m), "mailto:") {
			m = "mailto:" + m
		}
		parts = append(parts, "<"+m+">")
	}
	return strings.Join(parts, ", ")
}

func writeHeader(out *strings.Builder, name, value string) {
	out.WriteString(name)
	out.WriteString(": ")
	out.WriteString(value)
	out.WriteString("\r\n")
}

func rejectControlChars(field, value string) error {
	if strings.ContainsAny(value, "\r\n\x00") {
		return fmt.Errorf("outbound: %s contains a forbidden control character", field)
	}
	return nil
}

// parseOneAddress validates a single RFC 5322 mailbox and returns both the
// full header form ("Name <addr>", RFC 2047-safe) and the bracket-only
// envelope form ("<addr>").
func parseOneAddress(field, raw string) (header, envelope string, err error) {
	if strings.TrimSpace(raw) == "" {
		return "", "", fmt.Errorf("outbound: %s is required", field)
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return "", "", fmt.Errorf("outbound: %s is not a valid address: %w", field, err)
	}
	return formatAddress(addr), "<" + addr.Address + ">", nil
}

// parseAddressList validates a list of mailboxes and returns a
// comma-joined header value plus each entry's bracket-only envelope form.
func parseAddressList(field string, raw []string) (header string, envelope []string, err error) {
	if len(raw) == 0 {
		return "", nil, nil
	}
	headers := make([]string, 0, len(raw))
	for _, one := range raw {
		if err := rejectControlChars(field, one); err != nil {
			return "", nil, err
		}
		h, e, err := parseOneAddress(field, one)
		if err != nil {
			return "", nil, err
		}
		headers = append(headers, h)
		envelope = append(envelope, e)
	}
	return strings.Join(headers, ", "), envelope, nil
}

func formatAddress(addr *mail.Address) string {
	if addr.Name == "" {
		return "<" + addr.Address + ">"
	}
	if isASCII(addr.Name) {
		return (&mail.Address{Name: addr.Name, Address: addr.Address}).String()
	}
	return mime.QEncoding.Encode("UTF-8", addr.Name) + " <" + addr.Address + ">"
}

func encodeHeaderValue(s string) string {
	if isASCII(s) {
		return s
	}
	return mime.QEncoding.Encode("UTF-8", s)
}

func isASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

// base64Wrap encodes content and hard-wraps it at 76 columns with CRLF, as
// RFC 2045 requires for base64 body content.
func base64Wrap(content string) string {
	const lineLen = 76
	encoded := base64.StdEncoding.EncodeToString([]byte(content))
	var out strings.Builder
	for i := 0; i < len(encoded); i += lineLen {
		end := min(i+lineLen, len(encoded))
		out.WriteString(encoded[i:end])
		out.WriteString("\r\n")
	}
	return out.String()
}

// NewMessageID generates a random Message-ID local part for callers that
// do not want to derive it from their own MailX ID.
func NewMessageID(domain string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("outbound: generate message id: %w", err)
	}
	return "<" + hex.EncodeToString(b) + "@" + domain + ">", nil
}
