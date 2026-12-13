package humanauth

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Ferousco-dev/mailx/internal/database"
)

// AccountDeletionGracePeriod is how long a deleted account stays locked before
// the purge job permanently removes its row and solo workspaces.
const AccountDeletionGracePeriod = 30 * 24 * time.Hour

var (
	// ErrDeleteEmailMismatch is returned when the confirmation email does not
	// match the account's own email address.
	ErrDeleteEmailMismatch = errors.New("humanauth: confirmation email does not match")
	// ErrMustTransferOwnership is returned when the account owns a workspace
	// that still has other members.
	ErrMustTransferOwnership = errors.New("humanauth: must transfer ownership of shared workspace before deleting account")
	// ErrAccountAlreadyDeleting is returned on a duplicate deletion request.
	ErrAccountAlreadyDeleting = errors.New("humanauth: account deletion is already requested")
	// ErrAccountDeletionTokenInvalid covers unknown, used, or expired undo links.
	ErrAccountDeletionTokenInvalid = errors.New("humanauth: account deletion undo token is invalid or expired")
)

// RequestAccountDeletion verifies the person's email confirmation, password
// (when the account has one), and MFA code (when MFA is enabled), then
// atomically schedules the account and any solo workspaces for permanent
// deletion in 30 days, ends all sessions/keys/tokens, and emails an undo link.
func (s *Service) RequestAccountDeletion(ctx context.Context, humanID, emailConfirm, password, mfaCode string) (database.AccountDeletionResult, error) {
	h, err := s.db.GetHuman(ctx, humanID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return database.AccountDeletionResult{}, ErrInvalidToken
		}
		return database.AccountDeletionResult{}, fmt.Errorf("humanauth: get human for deletion: %w", err)
	}
	if h.DeletionRequestedAt != nil {
		return database.AccountDeletionResult{}, ErrAccountAlreadyDeleting
	}
	if normalizeEmailForCompare(emailConfirm) != normalizeEmailForCompare(h.Email) {
		return database.AccountDeletionResult{}, ErrDeleteEmailMismatch
	}
	if h.HasPassword() {
		if err := bcrypt.CompareHashAndPassword([]byte(h.PasswordHash), []byte(password)); err != nil {
			return database.AccountDeletionResult{}, ErrInvalidCredentials
		}
	}
	if h.MFAEnabled {
		if err := s.verifySecondFactorForHuman(ctx, h.ID, mfaCode); err != nil {
			return database.AccountDeletionResult{}, err
		}
	}

	rawUndo, err := generateRawToken()
	if err != nil {
		return database.AccountDeletionResult{}, err
	}
	now := s.now()
	purgeAfter := now.Add(AccountDeletionGracePeriod)

	res, err := s.db.RequestAccountDeletion(ctx, h.ID, hashRawToken(rawUndo), now, purgeAfter)
	if err != nil {
		switch {
		case errors.Is(err, database.ErrMustTransferOwnership):
			return database.AccountDeletionResult{}, ErrMustTransferOwnership
		case errors.Is(err, database.ErrAccountAlreadyDeleting):
			return database.AccountDeletionResult{}, ErrAccountAlreadyDeleting
		default:
			return database.AccountDeletionResult{}, fmt.Errorf("humanauth: request account deletion: %w", err)
		}
	}

	// Best-effort confirmation email with the 30-day undo link; a mailer hiccup
	// never rolls back the committed deletion lock.
	emailCtx, cancel := context.WithTimeout(ctx, verificationEmailSendTimeout)
	sendErr := s.sendDeletionConfirmationEmail(emailCtx, h, rawUndo, purgeAfter)
	cancel()
	if sendErr != nil {
		slog.Default().Error("account_deletion_email_failed", "human_id", h.ID, "error", sendErr.Error())
	}
	return res, nil
}

// CancelAccountDeletion consumes a single-use undo link emailed when deletion
// was requested and restores the account and its solo workspaces if the 30-day
// window has not passed.
func (s *Service) CancelAccountDeletion(ctx context.Context, rawToken string) error {
	tok := strings.TrimSpace(rawToken)
	if tok == "" {
		return ErrAccountDeletionTokenInvalid
	}
	if err := s.db.CancelAccountDeletion(ctx, hashRawToken(tok), s.now()); err != nil {
		if errors.Is(err, database.ErrAccountDeletionTokenInvalid) {
			return ErrAccountDeletionTokenInvalid
		}
		return fmt.Errorf("humanauth: cancel account deletion: %w", err)
	}
	return nil
}

func (s *Service) verifySecondFactorForHuman(ctx context.Context, humanID, code string) error {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return ErrMFACodeInvalid
	}
	m, err := s.db.GetMFASecrets(ctx, humanID)
	if err != nil {
		return fmt.Errorf("humanauth: get mfa for deletion: %w", err)
	}
	if !m.Enabled {
		return nil
	}
	now := s.now()
	var step *int64
	backupHash := ""
	if len(trimmed) == totpDigits {
		if s.mfaBox == nil {
			return ErrMFANotConfigured
		}
		if m.SecretCiphertext == nil {
			return ErrMFACodeInvalid
		}
		key, err := s.mfaBox.Decrypt(m.SecretCiphertext, m.SecretNonce, mfaAD(humanID))
		if err != nil {
			return fmt.Errorf("humanauth: open mfa secret: %w", err)
		}
		st, ok := verifyTOTP(key, trimmed, now)
		if !ok {
			return ErrMFACodeInvalid
		}
		step = &st
	} else {
		n := normalizeBackupCode(trimmed)
		if len(n) != 16 {
			return ErrMFACodeInvalid
		}
		backupHash = hashRawToken(n)
	}
	if err := s.db.ConsumeMFASecondFactor(ctx, humanID, now, step, backupHash); err != nil {
		if errors.Is(err, database.ErrMFAConsumed) {
			return ErrMFACodeInvalid
		}
		return fmt.Errorf("humanauth: consume second factor: %w", err)
	}
	return nil
}

func (s *Service) sendDeletionConfirmationEmail(ctx context.Context, h database.Human, rawToken string, purgeAfter time.Time) error {
	if s.mailer == nil {
		return fmt.Errorf("humanauth: no mailer is configured; cannot send deletion confirmation email")
	}
	if s.dashboardBaseURL == "" {
		return fmt.Errorf("humanauth: mailer is configured but dashboard base URL is not; refusing to send an unusable undo link")
	}
	link := s.dashboardBaseURL + "/restore-account?token=" + rawToken
	dateStr := purgeAfter.UTC().Format("January 2, 2006")
	text := "Hello " + h.Name + ",\n\n" +
		"Your MailX account is scheduled to be deleted for good on " + dateStr + " (30 days from now). " +
		"You cannot sign in while deletion is pending, and this email address cannot be reused once deleted.\n\n" +
		"If you change your mind before " + dateStr + ", cancel the deletion here:\n" + link + "\n\n" +
		"If you did not ask for this, open the link above right away and change your password."
	body := `<p>Hello ` + html.EscapeString(h.Name) + `,</p>` +
		`<p>Your MailX account is scheduled to be deleted for good on <strong>` + html.EscapeString(dateStr) + `</strong> (30 days from now). You cannot sign in while deletion is pending, and this email address cannot be reused once deleted.</p>` +
		`<p>If you change your mind before ` + html.EscapeString(dateStr) + `, you can cancel the deletion:</p>` +
		`<p><a href="` + html.EscapeString(link) + `" style="display:inline-block;padding:10px 18px;background:#111;color:#fff;text-decoration:none;border-radius:6px">Keep my account</a></p>` +
		`<p>If you did not ask for this, use the link above right away and change your password.</p>`
	return s.mailer.SendSystemEmail(ctx, h.Email, "Your MailX account will be deleted in 30 days", text, body)
}
