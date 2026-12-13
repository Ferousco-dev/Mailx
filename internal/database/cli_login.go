package database

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Browser login for the CLI (DEC-260): the OAuth device flow (RFC 8628).

const (
	// CLILoginTTL is how long a login code stays usable.
	CLILoginTTL = 10 * time.Minute
	// CLILoginPollInterval is the slowest the CLI may poll.
	CLILoginPollInterval = 3 * time.Second
	// userCodeAlphabet has no vowels (no words) and no look-alikes, as RFC
	// 8628 section 6.1 suggests: 20^8 codes.
	userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
)

var (
	// ErrCLILoginPending: not approved yet; keep polling.
	ErrCLILoginPending = errors.New("database: cli login pending")
	// ErrCLILoginSlowDown: polled faster than CLILoginPollInterval.
	ErrCLILoginSlowDown = errors.New("database: cli login polled too fast")
	// ErrCLILoginDenied: the person said no.
	ErrCLILoginDenied = errors.New("database: cli login denied")
	// ErrCLILoginExpired: expired, already used, or unknown.
	ErrCLILoginExpired = errors.New("database: cli login expired")
)

// CLILogin is a pending browser login, as the approval page sees it.
type CLILogin struct {
	ID         string
	UserCode   string // 8 letters, no dash
	ClientName string
	Status     string
	ExpiresAt  time.Time
}

// NewCLILogin is what the CLI receives: DeviceCode is secret and shown to
// nobody; UserCode is what the person checks in the browser.
type NewCLILogin struct {
	DeviceCode string
	UserCode   string
	ExpiresAt  time.Time
}

// NormalizeUserCode upper-cases a typed code and drops dashes and spaces.
func NormalizeUserCode(s string) string {
	s = strings.ToUpper(s)
	s = strings.NewReplacer("-", "", " ", "").Replace(s)
	return s
}

// FormatUserCode shows a code as XXXX-XXXX.
func FormatUserCode(code string) string {
	if len(code) != 8 {
		return code
	}
	return code[:4] + "-" + code[4:]
}

func hashDeviceCode(code string) []byte {
	sum := sha256.Sum256([]byte(code))
	return sum[:]
}

func randomUserCode() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, 8)
	for i, v := range b {
		// 256 % 20 == 16: values 240..255 would bias the first 16 letters,
		// so re-draw them.
		for v >= 240 {
			var one [1]byte
			if _, err := rand.Read(one[:]); err != nil {
				return "", err
			}
			v = one[0]
		}
		out[i] = userCodeAlphabet[int(v)%len(userCodeAlphabet)]
	}
	return string(out), nil
}

// CreateCLILogin starts a login for clientName (the computer's name, shown
// on the approval page). It also deletes a few long-expired rows.
func (db *DB) CreateCLILogin(ctx context.Context, clientName string, now time.Time) (NewCLILogin, error) {
	clientName = strings.TrimSpace(clientName)
	if clientName == "" {
		clientName = "a computer"
	}
	if r := []rune(clientName); len(r) > 64 {
		clientName = string(r[:64])
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return NewCLILogin{}, err
	}
	device := base64.RawURLEncoding.EncodeToString(raw)
	id, err := newID()
	if err != nil {
		return NewCLILogin{}, err
	}
	expires := now.Add(CLILoginTTL)
	if _, err := db.pool.Exec(ctx, `DELETE FROM cli_logins WHERE id IN (
		SELECT id FROM cli_logins WHERE expires_at < $1::timestamptz - interval '1 day' LIMIT 100)`, now); err != nil {
		return NewCLILogin{}, fmt.Errorf("database: prune cli logins: %w", normalizeErr(err))
	}
	for attempt := 0; attempt < 5; attempt++ {
		code, err := randomUserCode()
		if err != nil {
			return NewCLILogin{}, err
		}
		_, err = db.pool.Exec(ctx, `
			INSERT INTO cli_logins (id, device_code_hash, user_code, client_name, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, hashDeviceCode(device), code, clientName, now, expires)
		if errors.Is(normalizeErr(err), ErrConflict) {
			continue // user code collision: draw again
		}
		if err != nil {
			return NewCLILogin{}, fmt.Errorf("database: create cli login: %w", normalizeErr(err))
		}
		return NewCLILogin{DeviceCode: device, UserCode: code, ExpiresAt: expires}, nil
	}
	return NewCLILogin{}, errors.New("database: could not pick a free cli login code")
}

// GetPendingCLILogin returns a pending, unexpired login by its user code
// (ErrNotFound otherwise, so a used or expired code looks unknown).
func (db *DB) GetPendingCLILogin(ctx context.Context, userCode string, now time.Time) (CLILogin, error) {
	var l CLILogin
	err := db.pool.QueryRow(ctx, `
		SELECT id, user_code, client_name, status, expires_at FROM cli_logins
		WHERE user_code = $1 AND status = 'pending' AND expires_at > $2`,
		NormalizeUserCode(userCode), now).Scan(&l.ID, &l.UserCode, &l.ClientName, &l.Status, &l.ExpiresAt)
	if err != nil {
		return CLILogin{}, normalizeErr(err)
	}
	return l, nil
}

// ApproveCLILogin approves a pending login for tenantID by humanID. The
// caller must already have checked that humanID may mint keys there.
func (db *DB) ApproveCLILogin(ctx context.Context, userCode, tenantID, humanID string, now time.Time) error {
	tag, err := db.pool.Exec(ctx, `
		UPDATE cli_logins SET status = 'approved', tenant_id = $2, human_id = $3, approved_at = $4
		WHERE user_code = $1 AND status = 'pending' AND expires_at > $4`,
		NormalizeUserCode(userCode), tenantID, humanID, now)
	if err != nil {
		return fmt.Errorf("database: approve cli login: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DenyCLILogin refuses a pending login.
func (db *DB) DenyCLILogin(ctx context.Context, userCode string, now time.Time) error {
	tag, err := db.pool.Exec(ctx, `
		UPDATE cli_logins SET status = 'denied'
		WHERE user_code = $1 AND status = 'pending' AND expires_at > $2`, NormalizeUserCode(userCode), now)
	if err != nil {
		return fmt.Errorf("database: deny cli login: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ClaimCLILogin is the CLI's poll. An approved login is consumed exactly
// once and returns its tenant and client name; the caller then mints the
// key. Otherwise it returns one of the ErrCLILogin* errors.
//
// The claim is one guarded UPDATE (status = 'approved' in its WHERE): a
// racing second poll waits on the row lock, re-checks the WHERE against
// the committed 'consumed' row and matches nothing, so only one key is
// ever minted per login.
func (db *DB) ClaimCLILogin(ctx context.Context, deviceCode string, now time.Time) (tenantID, humanID, clientName string, err error) {
	hash := hashDeviceCode(deviceCode)
	err = db.pool.QueryRow(ctx, `
		UPDATE cli_logins c SET status = 'consumed', consumed_at = $2, last_polled_at = $2
		WHERE c.device_code_hash = $1 AND c.status = 'approved' AND c.expires_at > $2
		  AND EXISTS (SELECT 1 FROM humans h WHERE h.id = c.human_id AND h.deletion_requested_at IS NULL)
		  AND EXISTS (SELECT 1 FROM tenants t WHERE t.id = c.tenant_id AND t.deletion_requested_at IS NULL)
		RETURNING c.tenant_id, c.human_id, c.client_name`, hash, now).Scan(&tenantID, &humanID, &clientName)
	if err == nil {
		return tenantID, humanID, clientName, nil
	}
	if !errors.Is(normalizeErr(err), ErrNotFound) {
		return "", "", "", fmt.Errorf("database: claim cli login: %w", normalizeErr(err))
	}
	// Not claimable: record the poll and report why, from the row as it
	// was before this poll.
	var status string
	var expires time.Time
	var lastPoll *time.Time
	err = db.pool.QueryRow(ctx, `
		UPDATE cli_logins c SET last_polled_at = $2
		FROM (SELECT id, last_polled_at FROM cli_logins WHERE device_code_hash = $1) prev
		WHERE c.id = prev.id
		RETURNING c.status, c.expires_at, prev.last_polled_at`, hash, now).Scan(&status, &expires, &lastPoll)
	if errors.Is(normalizeErr(err), ErrNotFound) {
		return "", "", "", ErrCLILoginExpired
	}
	if err != nil {
		return "", "", "", fmt.Errorf("database: poll cli login: %w", normalizeErr(err))
	}
	return "", "", "", cliLoginPollState(status, expires, lastPoll, now)
}

// cliLoginPollState says why a login could not be claimed, from the row as
// it was before this poll.
func cliLoginPollState(status string, expires time.Time, lastPoll *time.Time, now time.Time) error {
	switch {
	case !expires.After(now), status == "consumed":
		return ErrCLILoginExpired
	case status == "approved":
		// Approved after the claim looked, and not yet expired: the next
		// poll claims it, so the CLI keeps polling.
		return ErrCLILoginPending
	case status == "denied":
		return ErrCLILoginDenied
	case lastPoll != nil && now.Sub(*lastPoll) < CLILoginPollInterval-time.Second:
		return ErrCLILoginSlowDown
	default:
		return ErrCLILoginPending
	}
}
