package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	MaxMessageTags   = 10
	MaxMessageTagLen = 128
)

// MessageTag is one caller-supplied label on an email.
type MessageTag struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// validTagToken: names exclude ':' because the list filter is
// ?tag=name:value and splits on the first ':'. Values may contain ':' but
// not leading or trailing spaces, which the filter trims away.
func validTagToken(s string, isValue bool) bool {
	if len(s) == 0 || len(s) > MaxMessageTagLen {
		return false
	}
	if isValue && strings.TrimSpace(s) != s {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			continue
		}
		switch c {
		case '-', '_', '.', '/':
			continue
		case ':', ' ':
			if isValue {
				continue
			}
		}
		return false
	}
	return true
}

// ValidateMessageTags checks count, character set, length, and uniqueness of tag names.
func ValidateMessageTags(tags []MessageTag) error {
	if len(tags) > MaxMessageTags {
		return fmt.Errorf("at most %d tags are allowed per email", MaxMessageTags)
	}
	seen := make(map[string]bool, len(tags))
	for _, t := range tags {
		if !validTagToken(t.Name, false) {
			return fmt.Errorf("invalid tag name %q: use 1-128 ASCII letters, digits, or -_./", t.Name)
		}
		if !validTagToken(t.Value, true) || strings.TrimSpace(t.Value) == "" {
			return fmt.Errorf("invalid tag value for %q: use 1-128 letters, digits, spaces or -_./: with no space at either end", t.Name)
		}
		lower := strings.ToLower(t.Name)
		if seen[lower] {
			return fmt.Errorf("duplicate tag name %q", t.Name)
		}
		seen[lower] = true
	}
	return nil
}

// ListMessageTags loads tags for one message ordered by name.
func (db *DB) ListMessageTags(ctx context.Context, messageID string) ([]MessageTag, error) {
	rows, err := db.pool.Query(ctx, `
		SELECT name, value FROM message_tags WHERE message_id = $1 ORDER BY name`, messageID)
	if err != nil {
		return nil, fmt.Errorf("database: list message tags: %w", normalizeErr(err))
	}
	defer rows.Close()
	var out []MessageTag
	for rows.Next() {
		var t MessageTag
		if err := rows.Scan(&t.Name, &t.Value); err != nil {
			return nil, fmt.Errorf("database: scan message tag: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListMessageTagsForMessages loads tags for a page of message IDs in one query.
func (db *DB) ListMessageTagsForMessages(ctx context.Context, messageIDs []string) (map[string][]MessageTag, error) {
	out := make(map[string][]MessageTag, len(messageIDs))
	if len(messageIDs) == 0 {
		return out, nil
	}
	rows, err := db.pool.Query(ctx, `
		SELECT message_id, name, value
		FROM message_tags
		WHERE message_id = ANY($1)
		ORDER BY message_id, name`, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("database: list message tags batch: %w", normalizeErr(err))
	}
	defer rows.Close()
	for rows.Next() {
		var mid string
		var t MessageTag
		if err := rows.Scan(&mid, &t.Name, &t.Value); err != nil {
			return nil, fmt.Errorf("database: scan message tag batch: %w", err)
		}
		out[mid] = append(out[mid], t)
	}
	return out, rows.Err()
}

// ListMessagesFiltered extends ListMessages with an optional tag (name, value) filter.
func (db *DB) ListMessagesFiltered(ctx context.Context, tenantID string, status *MessageStatus, tagFilter *MessageTag, limit int, after *MessageCursor) ([]Message, error) {
	if tagFilter == nil {
		return db.ListMessages(ctx, tenantID, status, limit, after)
	}
	if tenantID == "" {
		return nil, errors.New("database: tenant ID is empty")
	}
	if limit <= 0 || limit > 500 {
		return nil, fmt.Errorf("database: limit must be between 1 and 500, got %d", limit)
	}
	if status != nil && !status.valid() {
		return nil, fmt.Errorf("database: invalid status %q", *status)
	}
	var statusArg *string
	if status != nil {
		s := string(*status)
		statusArg = &s
	}
	var afterTime *time.Time
	var afterID *string
	if after != nil {
		afterTime = &after.CreatedAt
		afterID = &after.ID
	}
	rows, err := db.pool.Query(ctx, `
		SELECT m.id, m.tenant_id, m.mail_from, m.from_header, m.subject, m.message_id_header,
		       m.status, m.created_at, m.updated_at, m.queued_at, m.delivered_at, m.content_purged_at
		FROM messages m
		JOIN message_tags mt ON mt.message_id = m.id
		WHERE m.tenant_id = $1
		  AND mt.tenant_id = $1
		  AND mt.name = $6
		  AND mt.value = $7
		  AND ($2::text IS NULL OR m.status = $2)
		  AND ($3::timestamptz IS NULL OR (m.created_at, m.id) < ($3, $4))
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT $5`,
		tenantID, statusArg, afterTime, afterID, limit, tagFilter.Name, tagFilter.Value)
	if err != nil {
		return nil, fmt.Errorf("database: list messages by tag: %w", normalizeErr(err))
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var msg Message
		if err := rows.Scan(&msg.ID, &msg.TenantID, &msg.MailFrom, &msg.FromHeader, &msg.Subject, &msg.MessageIDHeader,
			&msg.Status, &msg.CreatedAt, &msg.UpdatedAt, &msg.QueuedAt, &msg.DeliveredAt, &msg.ContentPurgedAt); err != nil {
			return nil, fmt.Errorf("database: scan tagged message: %w", err)
		}
		out = append(out, msg)
	}
	return out, rows.Err()
}
