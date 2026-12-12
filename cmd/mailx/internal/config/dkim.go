package config

import (
	"crypto/subtle"
	"errors"
	"os"

	"github.com/Ferousco-dev/mailx/cmd/mailx/internal/obs"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/dkim"
	maildomain "github.com/Ferousco-dev/mailx/internal/domain"
	"github.com/Ferousco-dev/mailx/internal/secretbox"
)

// BuildDKIM wires DKIM key management and signing. MAILX_DKIM_MASTER_KEY
// (base64, 32 bytes) encrypts DKIM private keys at rest. It MUST differ from
// MAILX_WEBHOOK_MASTER_KEY: the two secrets protect unrelated data and must not
// share key material. Errors name the variables, never the values.
func BuildDKIM(db *database.DB, o obs.Obs) (*dkim.Service, error) {
	key, err := secretbox.DecodeKey(os.Getenv("MAILX_DKIM_MASTER_KEY"), "MAILX_DKIM_MASTER_KEY")
	if err != nil {
		return nil, err
	}
	if other, derr := secretbox.DecodeKey(os.Getenv("MAILX_WEBHOOK_MASTER_KEY"), "MAILX_WEBHOOK_MASTER_KEY"); derr == nil &&
		subtle.ConstantTimeCompare(key, other) == 1 {
		return nil, errors.New("MAILX_DKIM_MASTER_KEY must differ from MAILX_WEBHOOK_MASTER_KEY")
	}
	box, err := secretbox.New(key)
	if err != nil {
		return nil, err
	}
	var observer dkim.Observer
	if o.Metrics != nil {
		observer = o.Metrics
	}
	return dkim.NewService(db, box, maildomain.NewNetTXTResolver(), observer)
}
