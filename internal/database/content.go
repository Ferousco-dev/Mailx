package database

import (
	"context"
	"fmt"
)

// terminalStatusesSQL lists the message statuses after which SMTP is never
// attempted again. It must match DeliveryState.Terminal and the partial
// index in migration 000036.
const terminalStatusesSQL = `('delivered','failed','bounced','suppressed')`

// MarkContentForgotten records that a terminal message's content is gone:
// it clears the subject and From header and stamps content_purged_at.
// Callers delete the on-disk content first. A message that is not terminal
// is never touched (its content is still needed for delivery), and a
// message already forgotten is left as is; both return nil.
func (db *DB) MarkContentForgotten(ctx context.Context, messageID string) error {
	_, err := db.pool.Exec(ctx, `
		UPDATE messages
		   SET subject = '', from_header = '', content_purged_at = now()
		 WHERE id = $1
		   AND content_purged_at IS NULL
		   AND status IN `+terminalStatusesSQL, messageID)
	if err != nil {
		return fmt.Errorf("database: mark content forgotten: %w", normalizeErr(err))
	}
	return nil
}

// ListUnforgottenMessages returns up to limit terminal messages whose
// content has not been forgotten yet, oldest first. It backs the sweep that
// catches content left behind by a crash between the terminal outcome and
// the delete, and content from messages finished before v0.48.
func (db *DB) ListUnforgottenMessages(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("database: list unforgotten messages: limit must be positive")
	}
	rows, err := db.pool.Query(ctx, `
		SELECT id FROM messages
		 WHERE content_purged_at IS NULL
		   AND status IN `+terminalStatusesSQL+`
		 ORDER BY updated_at
		 LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("database: list unforgotten messages: %w", normalizeErr(err))
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("database: scan unforgotten message: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("database: list unforgotten messages: %w", normalizeErr(err))
	}
	return ids, nil
}

// MessageIsTerminal reports whether a message exists and has a terminal
// status. A missing message reports false with ErrNotFound.
func (db *DB) MessageIsTerminal(ctx context.Context, messageID string) (bool, error) {
	var terminal bool
	err := db.pool.QueryRow(ctx,
		`SELECT status IN `+terminalStatusesSQL+` FROM messages WHERE id = $1`, messageID,
	).Scan(&terminal)
	if err != nil {
		return false, normalizeErr(err)
	}
	return terminal, nil
}
