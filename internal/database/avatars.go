package database

import (
	"context"
	"fmt"
)

// AvatarPathPrefix is where uploaded pictures are served. humans.avatar_url
// holds AvatarPathPrefix + id for an uploaded picture.
const AvatarPathPrefix = "/v1/avatars/"

// SetHumanAvatar stores img (already re-encoded by internal/avatar) as the
// person's picture under a new random id, drops the one it replaces, and
// points humans.avatar_url at it, all in one transaction. A new id on every
// upload means the old address stops working at once.
func (db *DB) SetHumanAvatar(ctx context.Context, humanID string, img []byte) (string, error) {
	id, err := newID()
	if err != nil {
		return "", err
	}
	path := AvatarPathPrefix + id
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("database: begin set avatar: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE humans SET avatar_url = $2, updated_at = now() WHERE id = $1`, humanID, path)
	if err != nil {
		return "", fmt.Errorf("database: set avatar url: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return "", ErrNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM human_avatars WHERE human_id = $1`, humanID); err != nil {
		return "", fmt.Errorf("database: drop old avatar: %w", normalizeErr(err))
	}
	if _, err := tx.Exec(ctx, `INSERT INTO human_avatars (id, human_id, image) VALUES ($1, $2, $3)`, id, humanID, img); err != nil {
		return "", fmt.Errorf("database: insert avatar: %w", normalizeErr(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("database: commit avatar: %w", normalizeErr(err))
	}
	return path, nil
}

// ClearHumanAvatar removes the uploaded picture and clears avatar_url.
func (db *DB) ClearHumanAvatar(ctx context.Context, humanID string) error {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("database: begin clear avatar: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE humans SET avatar_url = NULL, updated_at = now() WHERE id = $1`, humanID)
	if err != nil {
		return fmt.Errorf("database: clear avatar url: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM human_avatars WHERE human_id = $1`, humanID); err != nil {
		return fmt.Errorf("database: delete avatar: %w", normalizeErr(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("database: commit clear avatar: %w", normalizeErr(err))
	}
	return nil
}

// GetAvatarImage returns the stored JPEG for an avatar id, or ErrNotFound.
func (db *DB) GetAvatarImage(ctx context.Context, id string) ([]byte, error) {
	var img []byte
	if err := db.pool.QueryRow(ctx, `SELECT image FROM human_avatars WHERE id = $1`, id).Scan(&img); err != nil {
		return nil, fmt.Errorf("database: get avatar: %w", normalizeErr(err))
	}
	return img, nil
}
