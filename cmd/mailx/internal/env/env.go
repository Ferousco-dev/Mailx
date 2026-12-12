// Package env reads process settings shared by the mailx command's
// subpackages.
package env

import (
	"log/slog"
	"os"
)

// StorageRoot honors MAILX_STORAGE_ROOT so containerized deployments can
// point FileStore at a mounted volume; empty falls through to
// storage.DefaultRoot.
func StorageRoot() string {
	return os.Getenv("MAILX_STORAGE_ROOT")
}

// APIKeyPepper loads the optional HMAC pepper for API-key verifier
// hashing (see internal/auth's package doc for exactly what it does and
// does not protect against). Unset is a valid, documented local-dev
// choice — MailX does not refuse to start without one, but never invents
// a default value, since a "default pepper" baked into the binary would
// protect nothing a public source repository can't also read.
func APIKeyPepper() []byte {
	if p := os.Getenv("MAILX_API_KEY_PEPPER"); p != "" {
		return []byte(p)
	}
	slog.Warn("api_key_pepper_not_set", "detail", "API key verifiers are unkeyed SHA-256; fine for local development, set MAILX_API_KEY_PEPPER before handling real credentials")
	return nil
}
