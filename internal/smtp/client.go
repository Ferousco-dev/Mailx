// Package smtp — outbound client orchestration.
//
// This file owns the SMTP conversation flow only:
//
//	connect → 220 → EHLO (HELO fallback) → MAIL FROM → RCPT TO →
//	DATA → 354 → body → final response → QUIT.
//
// Focused helpers live in sibling files:
//   - client_config.go   : ClientConfig, defaults, normalization
//   - client_reply.go    : readReply, parseReplyLine, splitEnhanced
//   - client_data.go     : serializeForDATA (CRLF + dot-stuffing + terminator)
//   - client_error.go    : Stage, DeliveryError, IsTemporary, replyError
package smtp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/Ferousco-dev/mailx/internal/mail"
)

// DeliveryRequest names a single outbound SMTP hop.
type DeliveryRequest struct {
	// Address is a host:port suitable for net.Dial. No DNS/MX is performed.
	Address string
	// Envelope carries MAIL FROM (allowing null reverse path) and RCPT TO
	// recipients. Envelope recipients are used directly; message headers are
	// never inspected for routing.
	Envelope mail.Envelope
	// Raw is the RFC 5322 message content to transmit as SMTP DATA. The
	// client normalizes bare LF to CRLF, dot-stuffs any leading dot, and
	// appends the ".\r\n" terminator.
	Raw string
	// Auth, when non-nil, makes this send a trusted-relay submission: TLS is
	// mandatory and the client authenticates before MAIL FROM. It is copied at
	// Send so concurrent sends can never share or alias credentials. Direct MX
	// delivery never sets it.
	Auth *Credentials
}

// DeliveryResult reports what happened. Accepted is true only after the
// remote server returned a 2xx reply to the DATA terminator. QuitError is
// set when the transaction succeeded but the QUIT exchange failed — the
// message is still considered accepted in that case.
type DeliveryResult struct {
	Accepted     bool
	FinalCode    int
	FinalMessage string
	QuitError    error
	// TLS describes the TLS decision for this Send. It is populated on both
	// success and failure and contains no host names or certificate data.
	TLS TLSInfo
	// Auth describes the AUTH decision (populated on success and failure);
	// it carries no credential-derived data.
	Auth AuthInfo
}

// Client delivers one message per Send call over a fresh TCP connection.
// A zero Client is not usable; construct with NewClient.
type Client struct {
	config   ClientConfig
	dialer   func(ctx context.Context, network, address string) (net.Conn, error)
	lookupIP func(ctx context.Context, host string) ([]netip.Addr, error)
}

// NewClient validates config and returns a ready client.
func NewClient(config ClientConfig) (*Client, error) {
	normalized, err := config.normalized()
	if err != nil {
		return nil, err
	}
	// DialTimeout is already enforced via dialCtx in Send (see below); the
	// Dialer itself only needs LocalAddr, never a duplicate Timeout field.
	dialer := &net.Dialer{}
	if normalized.SourceIP != nil {
		// Port 0: let the OS pick an ephemeral source port, only the IP is
		// pinned. A bad/unassigned SourceIP fails at Dial time with a clear
		// "bind: cannot assign requested address" — never silently ignored.
		dialer.LocalAddr = &net.TCPAddr{IP: normalized.SourceIP}
	}
	client := &Client{
		config:   normalized,
		dialer:   dialer.DialContext,
		lookupIP: defaultLookupIP,
	}
	if !normalized.AllowPrivate {
		client.dialer = client.dialPublic(dialer.DialContext)
	}
	return client, nil
}

// Send performs one outbound SMTP transaction. It is safe for concurrent use.
func (c *Client) Send(ctx context.Context, req DeliveryRequest) (DeliveryResult, error) {
	if req.Address == "" {
		return DeliveryResult{}, &DeliveryError{Stage: StageInvalidInput, Err: errors.New("destination address is empty")}
	}
	if err := validateEnvelopePath(req.Envelope.MailFrom, true); err != nil {
		return DeliveryResult{}, &DeliveryError{Stage: StageInvalidInput, Err: err}
	}
	if len(req.Envelope.Recipients) == 0 {
		return DeliveryResult{}, &DeliveryError{Stage: StageInvalidInput, Err: errors.New("envelope has no recipients")}
	}
	for _, r := range req.Envelope.Recipients {
		if err := validateEnvelopePath(r, false); err != nil {
			return DeliveryResult{}, &DeliveryError{Stage: StageInvalidInput, Recipient: r, Err: err}
		}
	}

	var creds *Credentials
	if req.Auth != nil {
		if err := req.Auth.Validate(); err != nil {
			return DeliveryResult{}, &DeliveryError{Stage: StageInvalidInput, Err: err}
		}
		c := *req.Auth // private copy: no aliasing between concurrent sends
		creds = &c
	}
	dialCtx, cancelDial := context.WithTimeout(ctx, c.config.DialTimeout)
	conn, err := c.dialer(dialCtx, "tcp", req.Address)
	cancelDial()
	if err != nil {
		return DeliveryResult{}, &DeliveryError{Stage: StageDial, Err: err}
	}
	session := &clientSession{
		raw: conn, conn: conn, config: c.config, serverName: hostOf(req.Address), creds: creds,
		reader: bufio.NewReaderSize(conn, c.config.MaxReplyLineBytes*2),
		ctx:    ctx,
	}
	if c.config.SessionTimeout > 0 {
		session.sessionDeadline = time.Now().Add(c.config.SessionTimeout)
	}
	defer session.close()

	// Propagate context cancellation to the socket so blocked reads/writes
	// return promptly.
	stopWatch := session.watchContext(ctx)
	defer stopWatch()

	result, err := session.run(ctx, req)
	result.TLS = session.tls
	result.Auth = session.auth
	session.notifyTLS()
	session.notifyAuth()
	return result, err
}

// hostOf returns the host part of a host:port address; it is the identity
// the peer certificate is verified against under STARTTLS.
func hostOf(address string) string {
	if h, _, err := net.SplitHostPort(address); err == nil {
		return h
	}
	return address
}

// clientSession owns one outbound SMTP connection. Its reply-parsing methods
// live in client_reply.go so this file stays focused on protocol flow.
type clientSession struct {
	// raw is the TCP connection for the whole session. It never changes, so the
	// context watcher can set deadlines on it without racing the TLS upgrade.
	raw net.Conn
	// conn is what protocol I/O uses: raw before STARTTLS, the TLS conn after.
	conn       net.Conn
	config     ClientConfig
	reader     *bufio.Reader
	serverName string
	// caps holds the extensions from the most recent EHLO only; it is cleared
	// when a TLS handshake begins.
	caps            capabilities
	tls             TLSInfo
	creds           *Credentials // nil for direct delivery
	auth            AuthInfo
	ctx             context.Context
	sessionDeadline time.Time
	deadlineMu      sync.Mutex
}

// effectiveDeadline returns the tightest active deadline across perOp,
// sessionDeadline, and ctx.Deadline(), failing immediately if ctx is already
// canceled (so post-cancellation calls such as QUIT never overwrite the
// socket deadline with a fresh 5-minute timeout). Callers setting socket
// deadlines must hold deadlineMu so watchContext cannot race between the
// ctx.Err() check and Set*Deadline.
func (s *clientSession) effectiveDeadline(perOp time.Duration) (time.Time, error) {
	if s.ctx != nil && s.ctx.Err() != nil {
		return time.Time{}, s.ctx.Err()
	}
	var d time.Time
	if perOp > 0 {
		d = time.Now().Add(perOp)
	}
	if !s.sessionDeadline.IsZero() && (d.IsZero() || s.sessionDeadline.Before(d)) {
		d = s.sessionDeadline
	}
	if s.ctx != nil {
		if cd, ok := s.ctx.Deadline(); ok && (d.IsZero() || cd.Before(d)) {
			d = cd
		}
	}
	return d, nil
}

func (s *clientSession) setReadDeadline(perOp time.Duration) error {
	s.deadlineMu.Lock()
	defer s.deadlineMu.Unlock()
	deadline, err := s.effectiveDeadline(perOp)
	if err != nil {
		return err
	}
	if !deadline.IsZero() {
		return s.conn.SetReadDeadline(deadline)
	}
	return nil
}

func (s *clientSession) setWriteDeadline(perOp time.Duration) error {
	s.deadlineMu.Lock()
	defer s.deadlineMu.Unlock()
	deadline, err := s.effectiveDeadline(perOp)
	if err != nil {
		return err
	}
	if !deadline.IsZero() {
		return s.conn.SetWriteDeadline(deadline)
	}
	return nil
}

func (s *clientSession) close() {
	if s.conn != s.raw {
		// Bound the close_notify write so a stalled peer cannot hold the worker.
		_ = s.raw.SetWriteDeadline(time.Now().Add(time.Second))
		_ = s.conn.Close()
	}
	_ = s.raw.Close()
}

// watchContext arranges for ctx cancellation to unblock the connection by
// setting an immediate deadline. The returned func stops the watcher.
func (s *clientSession) watchContext(ctx context.Context) func() {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			s.deadlineMu.Lock()
			_ = s.raw.SetDeadline(time.Unix(1, 0))
			s.deadlineMu.Unlock()
		case <-done:
		}
	}()
	return func() { close(done) }
}

func (s *clientSession) run(ctx context.Context, req DeliveryRequest) (DeliveryResult, error) {
	// 1) Greeting.
	code, _, msg, err := s.readReply()
	if err != nil {
		return DeliveryResult{}, deliveryErrorFromRead(StageGreeting, err)
	}
	if code != 220 {
		return DeliveryResult{}, replyError(StageGreeting, code, "", msg)
	}

	// 2) EHLO (HELO fallback), then the TLS decision (client_tls.go). MAIL FROM
	// below only ever runs on a connection whose security state is settled and
	// whose capabilities come from the latest EHLO.
	if derr := s.hello(); derr != nil {
		return DeliveryResult{}, derr
	}
	if derr := s.secure(ctx); derr != nil {
		return DeliveryResult{}, derr
	}
	// AUTH runs only on a verified TLS session and only from the post-TLS
	// capabilities; MAIL FROM below is unreachable until it succeeds.
	if derr := s.authenticate(ctx); derr != nil {
		return DeliveryResult{}, derr
	}

	// 3) MAIL FROM.
	code, enh, msg, err := s.command("MAIL FROM:" + req.Envelope.MailFrom)
	if err != nil {
		return DeliveryResult{}, deliveryErrorFromRead(StageMailFrom, err)
	}
	if code < 200 || code >= 300 {
		return DeliveryResult{}, replyError(StageMailFrom, code, enh, msg)
	}

	// 4) RCPT TO — one per recipient. All-or-error for v0.7.
	for _, recipient := range req.Envelope.Recipients {
		code, enh, msg, err = s.command("RCPT TO:" + recipient)
		if err != nil {
			return DeliveryResult{}, deliveryErrorFromRead(StageRcptTo, err)
		}
		if code < 200 || code >= 300 {
			e := replyError(StageRcptTo, code, enh, msg)
			e.Recipient = recipient
			return DeliveryResult{}, e
		}
	}

	// 5) DATA — must see 354 before writing any message bytes.
	code, enh, msg, err = s.command("DATA")
	if err != nil {
		return DeliveryResult{}, deliveryErrorFromRead(StageData, err)
	}
	if code != 354 {
		return DeliveryResult{}, replyError(StageData, code, enh, msg)
	}

	// 6) Serialize + dot-stuff + terminate (see client_data.go).
	if err := s.write(serializeForDATA(req.Raw)); err != nil {
		return DeliveryResult{}, &DeliveryError{Stage: StageMessage, Temporary: true, Err: err}
	}

	// 7) Final DATA response — the only signal of acceptance.
	code, enh, msg, err = s.readReply()
	if err != nil {
		return DeliveryResult{}, deliveryErrorFromRead(StageDataResponse, err)
	}
	if code < 200 || code >= 300 {
		return DeliveryResult{}, replyError(StageDataResponse, code, enh, msg)
	}

	result := DeliveryResult{Accepted: true, FinalCode: code, FinalMessage: msg}

	// 8) QUIT — failure here does NOT unaccept the message.
	if qCode, _, qMsg, qErr := s.command("QUIT"); qErr != nil {
		result.QuitError = &DeliveryError{Stage: StageQuit, Err: qErr}
	} else if qCode != 221 {
		result.QuitError = replyError(StageQuit, qCode, "", qMsg)
	}
	return result, nil
}

// hello sends EHLO, falling back to HELO on a 5xx per RFC 5321 section 3.2,
// and records the advertised capabilities (none after HELO).
func (s *clientSession) hello() *DeliveryError {
	code, _, msg, err := s.command("EHLO " + s.config.Identity)
	if err != nil {
		return deliveryErrorFromRead(StageEHLO, err)
	}
	if code == 250 {
		s.caps = parseCapabilities(msg)
		return nil
	}
	if code < 500 || code > 599 {
		return replyError(StageEHLO, code, "", msg)
	}
	code, _, msg, err = s.command("HELO " + s.config.Identity)
	if err != nil {
		return deliveryErrorFromRead(StageHELO, err)
	}
	if code != 250 {
		return replyError(StageHELO, code, "", msg)
	}
	s.caps = capabilities{}
	return nil
}

func (s *clientSession) command(line string) (int, string, string, error) {
	if err := s.write(line + "\r\n"); err != nil {
		return 0, "", "", err
	}
	return s.readReply()
}

func (s *clientSession) write(payload string) error {
	if err := s.setWriteDeadline(s.config.WriteTimeout); err != nil {
		return err
	}
	buf := []byte(payload)
	for len(buf) > 0 {
		if s.ctx != nil && s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		n, err := s.conn.Write(buf)
		if err != nil {
			return err
		}
		buf = buf[n:]
	}
	return nil
}

// validateEnvelopePath is MailX's single owner of envelope-path safety on the
// outbound side: it enforces bracketed form, rejects CR/LF/NUL injection, and
// gates the null reverse path. Anything MailX writes into MAIL FROM or RCPT TO
// passes through here first.
func validateEnvelopePath(path string, allowNull bool) error {
	if strings.ContainsAny(path, "\r\n\x00") {
		return fmt.Errorf("envelope path contains forbidden control character")
	}
	if !strings.HasPrefix(path, "<") || !strings.HasSuffix(path, ">") {
		return fmt.Errorf("envelope path must be angle-bracketed")
	}
	if path == "<>" {
		if allowNull {
			return nil
		}
		return fmt.Errorf("null reverse path not allowed for recipient")
	}
	return nil
}
