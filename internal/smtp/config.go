package smtp

import (
	"fmt"
	"time"
)

const (
	// DefaultCommandLineLimit includes the terminating CRLF, per RFC 5321.
	DefaultCommandLineLimit = 512
	// DefaultMaxMessageSize is 10 MiB of canonicalized SMTP DATA content.
	DefaultMaxMessageSize int64 = 10 * 1024 * 1024
	// DefaultMaxConnections bounds active SMTP sessions per server instance.
	DefaultMaxConnections = 100
	// DefaultMaxRecipients caps RCPT TO entries per transaction, per RFC 5321.
	DefaultMaxRecipients = 100
	// DefaultMaxCommands bounds total commands per SMTP session (above
	// DefaultMaxRecipients + transaction framing so a full 100-recipient send fits).
	DefaultMaxCommands = 200
	// DefaultMaxErrors bounds protocol/syntax/sequence errors before disconnecting.
	DefaultMaxErrors = 20
	// DefaultMaxAuthFailures bounds failed AUTH attempts per session.
	DefaultMaxAuthFailures = 5
	// DefaultMaxDiscardBytes caps discarded bytes after DATA becomes oversized
	// or malformed before hard-closing the connection.
	DefaultMaxDiscardBytes int64 = 1 * 1024 * 1024
	// DefaultPreAuthTimeout bounds how long an unauthenticated client may stay
	// connected when RequireAuth is enabled.
	DefaultPreAuthTimeout = 30 * time.Second
	// DefaultMaxSessionDuration bounds total wall-clock lifetime of one SMTP
	// connection so keepalive NOOP loops cannot hold slots indefinitely.
	DefaultMaxSessionDuration = 15 * time.Minute
	defaultTimeout            = 5 * time.Minute
)

// Config contains per-server transport safety settings. A zero timeout
// disables its corresponding deadline. A zero MaxMessageSize selects the
// finite default rather than disabling message-size protection.
type Config struct {
	CommandLineLimit int
	ReadTimeout      time.Duration
	WriteTimeout     time.Duration
	// MaxMessageSize counts canonical message bytes after dot unstuffing,
	// including stored CRLF endings and excluding the DATA terminator.
	MaxMessageSize int64
	// MaxConnections limits concurrently active SMTP connection handlers.
	// Zero selects DefaultMaxConnections.
	MaxConnections int
	// MaxRecipients caps RCPT TO entries in one transaction. Zero selects
	// DefaultMaxRecipients.
	MaxRecipients int
	// MaxCommands caps total commands accepted in one session. Zero selects
	// DefaultMaxCommands.
	MaxCommands int
	// MaxErrors caps protocol/syntax/sequence errors before disconnecting.
	// Zero selects DefaultMaxErrors.
	MaxErrors int
	// MaxAuthFailures caps failed AUTH attempts before disconnecting. Zero
	// selects DefaultMaxAuthFailures.
	MaxAuthFailures int
	// MaxDiscardBytes caps how many excess bytes readData will discard after a
	// message exceeds MaxMessageSize or fails framing before aborting the
	// connection. Zero selects DefaultMaxDiscardBytes.
	MaxDiscardBytes int64
	// PreAuthTimeout bounds the time allowed to authenticate when RequireAuth
	// is true. Zero selects DefaultPreAuthTimeout.
	PreAuthTimeout time.Duration
	// MaxSessionDuration caps total connection lifetime. Zero selects
	// DefaultMaxSessionDuration.
	MaxSessionDuration time.Duration
	// Observer receives session events; nil disables observation.
	Observer Observer
	// RequireAuth, when true, rejects MAIL FROM until AUTH succeeds.
	RequireAuth bool
	// Authenticator verifies user/pass and returns the owning tenant id.
	Authenticator func(user, pass string) (tenantID string, ok bool)
}

func DefaultConfig() Config {
	return Config{
		CommandLineLimit:   DefaultCommandLineLimit,
		ReadTimeout:        defaultTimeout,
		WriteTimeout:       defaultTimeout,
		MaxMessageSize:     DefaultMaxMessageSize,
		MaxConnections:     DefaultMaxConnections,
		MaxRecipients:      DefaultMaxRecipients,
		MaxCommands:        DefaultMaxCommands,
		MaxErrors:          DefaultMaxErrors,
		MaxAuthFailures:    DefaultMaxAuthFailures,
		MaxDiscardBytes:    DefaultMaxDiscardBytes,
		PreAuthTimeout:     DefaultPreAuthTimeout,
		MaxSessionDuration: DefaultMaxSessionDuration,
	}
}

func (c Config) normalized() (Config, error) {
	if c.MaxMessageSize == 0 {
		c.MaxMessageSize = DefaultMaxMessageSize
	}
	if c.MaxConnections == 0 {
		c.MaxConnections = DefaultMaxConnections
	}
	if c.MaxRecipients == 0 {
		c.MaxRecipients = DefaultMaxRecipients
	}
	if c.MaxCommands == 0 {
		c.MaxCommands = DefaultMaxCommands
	}
	if c.MaxErrors == 0 {
		c.MaxErrors = DefaultMaxErrors
	}
	if c.MaxAuthFailures == 0 {
		c.MaxAuthFailures = DefaultMaxAuthFailures
	}
	if c.MaxDiscardBytes == 0 {
		c.MaxDiscardBytes = DefaultMaxDiscardBytes
	}
	if c.PreAuthTimeout == 0 {
		c.PreAuthTimeout = DefaultPreAuthTimeout
	}
	if c.MaxSessionDuration == 0 {
		c.MaxSessionDuration = DefaultMaxSessionDuration
	}
	if c.CommandLineLimit < DefaultCommandLineLimit {
		return Config{}, fmt.Errorf("SMTP command line limit must be at least %d octets including CRLF", DefaultCommandLineLimit)
	}
	if c.ReadTimeout < 0 || c.WriteTimeout < 0 || c.PreAuthTimeout < 0 || c.MaxSessionDuration < 0 {
		return Config{}, fmt.Errorf("SMTP timeouts must not be negative")
	}
	if c.MaxMessageSize < 0 || c.MaxDiscardBytes < 0 {
		return Config{}, fmt.Errorf("SMTP maximum message size must not be negative")
	}
	if c.MaxConnections < 0 || c.MaxRecipients < 0 || c.MaxCommands < 0 || c.MaxErrors < 0 || c.MaxAuthFailures < 0 {
		return Config{}, fmt.Errorf("SMTP limits must not be negative")
	}
	return c, nil
}

func (c Config) validate() error {
	_, err := c.normalized()
	return err
}
