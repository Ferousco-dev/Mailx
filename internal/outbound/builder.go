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
	"strings"
	"time"
	"unicode"
)

var (
	ErrEmptyBody   = errors.New("outbound: message has neither text nor html body")
	ErrNoRecipient = errors.New("outbound: message has no recipients")
)

// Attachment is an optional binary or text attachment to include in a built
// message (used when forwarding SMTP-submitted messages with attachments).
type Attachment struct {
	Filename    string
	ContentType string
	Content     []byte
}

// Request is everything needed to build one outbound message. Bcc is part
// of the SMTP envelope but MUST NOT appear in the built headers.
//
// When EnvelopeRecipients is non-empty (SMTP submission), delivery routing
// uses EnvelopeRecipients strictly while To/Cc remain the visible RFC 5322
// headers (RFC 5321 §2.3.1/§3.6.3).
type Request struct {
	From               string
	To                 []string
	Cc                 []string
	Bcc                []string
	EnvelopeRecipients []string
	ReplyTo            string
	Subject            string
	Text               string
	HTML               string
	Attachments        []Attachment
	MessageID               string // e.g. "<hex@mailx.local>"; caller supplies so it can match the API's own email ID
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
	if len(attachments) == 0 {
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

	mixed := multipart.NewWriter(w)
	if text != "" || html != "" {
		var inner bytes.Buffer
		altBoundary, err := writeBody(&inner, text, html)
		if err != nil {
			return "", "", err
		}
		h := make(textproto.MIMEHeader)
		if altBoundary != "" {
			h.Set("Content-Type", fmt.Sprintf("multipart/alternative; boundary=%q", altBoundary))
		} else if html != "" {
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Content-Transfer-Encoding", "base64")
		} else {
			h.Set("Content-Type", "text/plain; charset=utf-8")
			h.Set("Content-Transfer-Encoding", "base64")
		}
		part, err := mixed.CreatePart(h)
		if err != nil {
			return "", "", err
		}
		if _, err := part.Write(inner.Bytes()); err != nil {
			return "", "", err
		}
	}
	for _, att := range attachments {
		ct := strings.TrimSpace(att.ContentType)
		if ct == "" || strings.ContainsAny(ct, "\r\n\x00") {
			ct = "application/octet-stream"
		} else if mt, _, perr := mime.ParseMediaType(ct); perr == nil && mt != "" {
			ct = mt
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
		disp := mime.FormatMediaType("attachment", params)
		if disp == "" {
			disp = "attachment"
		}
		h.Set("Content-Disposition", disp)
		part, err := mixed.CreatePart(h)
		if err != nil {
			return "", "", err
		}
		if _, err := part.Write([]byte(base64WrapBytes(att.Content))); err != nil {
			return "", "", err
		}
	}
	if err := mixed.Close(); err != nil {
		return "", "", err
	}
	return fmt.Sprintf("multipart/mixed;\r\n\tboundary=%q", mixed.Boundary()), "", nil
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
