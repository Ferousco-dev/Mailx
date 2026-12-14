package smtp

import (
	"fmt"
	"net"
	"strings"
	"time"
)

const (
	// DefaultReplyLineLimit follows RFC 5321 §4.5.3.1.5: 512 octets including CRLF.
	DefaultReplyLineLimit = 512
	// DefaultReplyLineCount caps multiline reply length to a defensible bound.
	DefaultReplyLineCount = 128
	defaultClientTimeout  = 5 * time.Minute
	// defaultSessionTimeout bounds a whole session. RFC 5321 section
	// 4.5.3.2.6 allows a server 10 minutes to answer the end of DATA, and
	// attachments now allow ~20 MiB messages, so 2 minutes failed slow MXes
	// permanently. The worker renews its queue lease meanwhile (audit H14).
	defaultSessionTimeout = 10 * time.Minute
	defaultDialTimeout    = 30 * time.Second
	defaultClientIdentity = "localhost"
)

// ClientConfig configures per-instance timeouts and the EHLO identity. All
// fields are read-only after construction so Client.Send is safe to call from
// multiple goroutines concurrently.
type ClientConfig struct {
	// Identity is the EHLO/HELO argument. Must not contain CR, LF, NUL or
	// spaces. Empty selects "localhost".
	Identity string
	// DialTimeout bounds the TCP connect. Zero selects a finite default.
	DialTimeout time.Duration
	// ReadTimeout bounds each SMTP reply (all continuation lines combined). Zero selects the default.
	ReadTimeout time.Duration
	// WriteTimeout bounds each SMTP write. Zero selects the default.
	WriteTimeout time.Duration
	// SessionTimeout caps total wall-clock duration of one SMTP delivery
	// session across greeting, STARTTLS, commands, and DATA so a tarpit MX
	// cannot hold a worker indefinitely. Zero selects defaultSessionTimeout.
	SessionTimeout time.Duration
	// MaxReplyLineBytes caps one SMTP reply line including CRLF. Zero
	// selects DefaultReplyLineLimit.
	MaxReplyLineBytes int
	// MaxReplyLines caps the number of continuation lines in one reply.
	// Zero selects DefaultReplyLineCount.
	MaxReplyLines int
	// TLS configures outbound STARTTLS. The zero value is opportunistic TLS
	// with certificate verification and a finite handshake timeout.
	TLS TLSConfig
	// AuthObserver receives one bounded event per Send that carried
	// credentials. Nil disables it; a panicking observer cannot affect delivery.
	AuthObserver AuthObserver
	// SourceIP, if set, binds the outbound TCP connection's local address
	// (v0.39 sending pools: a direct-delivery pool member's configured
	// egress IP). Nil means the OS chooses — unchanged pre-v0.39 behavior.
	// Actually dialing from this address (not just recording it) matters:
	// PTR/SPF/reputation are properties of the IP a receiver's TCP stack
	// actually observes, not of a database column (see client.go's dialer).
	SourceIP net.IP
	// AllowPrivate permits dialing loopback, RFC 1918 private, link-local,
	// and other non-public IP addresses. It defaults to false (fail-closed)
	// so direct-MX delivery cannot be used for SSRF against localhost,
	// internal services, or cloud metadata endpoints. Set true only for an
	// explicitly operator-configured relay or local tests.
	AllowPrivate bool
}

// DefaultClientConfig returns the finite default configuration.
func DefaultClientConfig() ClientConfig {
	c, _ := ClientConfig{}.normalized()
	return c
}

func (c ClientConfig) normalized() (ClientConfig, error) {
	if c.Identity == "" {
		c.Identity = defaultClientIdentity
	}
	if strings.ContainsAny(c.Identity, "\r\n\x00 \t") {
		return ClientConfig{}, fmt.Errorf("SMTP client identity contains forbidden characters")
	}
	if c.DialTimeout == 0 {
		c.DialTimeout = defaultDialTimeout
	}
	if c.ReadTimeout == 0 {
		c.ReadTimeout = defaultClientTimeout
	}
	if c.WriteTimeout == 0 {
		c.WriteTimeout = defaultClientTimeout
	}
	if c.SessionTimeout == 0 {
		c.SessionTimeout = defaultSessionTimeout
	}
	if c.MaxReplyLineBytes == 0 {
		c.MaxReplyLineBytes = DefaultReplyLineLimit
	}
	if c.MaxReplyLines == 0 {
		c.MaxReplyLines = DefaultReplyLineCount
	}
	if c.TLS.HandshakeTimeout == 0 {
		c.TLS.HandshakeTimeout = defaultTLSHandshakeTimeout
	}
	if c.TLS.HandshakeTimeout < 0 {
		return ClientConfig{}, fmt.Errorf("SMTP TLS handshake timeout must not be negative")
	}
	if c.TLS.Policy != TLSOpportunistic && c.TLS.Policy != TLSRequired {
		return ClientConfig{}, fmt.Errorf("SMTP TLS policy is not recognized")
	}
	if c.DialTimeout < 0 || c.ReadTimeout < 0 || c.WriteTimeout < 0 || c.SessionTimeout < 0 {
		return ClientConfig{}, fmt.Errorf("SMTP client timeouts must not be negative")
	}
	if c.MaxReplyLineBytes < DefaultReplyLineLimit {
		return ClientConfig{}, fmt.Errorf("SMTP client reply line limit must be at least %d octets", DefaultReplyLineLimit)
	}
	if c.MaxReplyLines <= 0 {
		return ClientConfig{}, fmt.Errorf("SMTP client reply line count must be positive")
	}
	return c, nil
}
