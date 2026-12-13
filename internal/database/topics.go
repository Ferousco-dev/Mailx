package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/suppression"
)

// SubscriptionTopic is a tenant-defined category (e.g. "newsletter", "receipts")
// that recipients can unsubscribe from independently.
type SubscriptionTopic struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"-"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// TopicUnsubscribe records one address opted out of one topic.
type TopicUnsubscribe struct {
	ID        string    `json:"id"`
	TopicID   string    `json:"topic_id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}

func (db *DB) CreateTopic(ctx context.Context, tenantID, name, description string) (SubscriptionTopic, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if tenantID == "" || name == "" || len(name) > 128 {
		return SubscriptionTopic{}, errors.New("database: invalid topic name")
	}
	if len(description) > 500 {
		return SubscriptionTopic{}, errors.New("database: topic description too long")
	}
	id, err := newID()
	if err != nil {
		return SubscriptionTopic{}, err
	}
	var t SubscriptionTopic
	err = db.pool.QueryRow(ctx, `
		INSERT INTO subscription_topics (id, tenant_id, name, description)
		VALUES ($1, $2, $3, $4)
		RETURNING id, tenant_id, name, description, created_at`,
		id, tenantID, name, description,
	).Scan(&t.ID, &t.TenantID, &t.Name, &t.Description, &t.CreatedAt)
	if err != nil {
		return SubscriptionTopic{}, normalizeErr(err)
	}
	return t, nil
}

func (db *DB) GetTopic(ctx context.Context, tenantID, id string) (SubscriptionTopic, error) {
	var t SubscriptionTopic
	err := db.pool.QueryRow(ctx, `
		SELECT id, tenant_id, name, description, created_at
		FROM subscription_topics WHERE tenant_id = $1 AND id = $2`,
		tenantID, id,
	).Scan(&t.ID, &t.TenantID, &t.Name, &t.Description, &t.CreatedAt)
	if err != nil {
		return SubscriptionTopic{}, normalizeErr(err)
	}
	return t, nil
}

func (db *DB) ListTopics(ctx context.Context, tenantID string, limit int) ([]SubscriptionTopic, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := db.pool.Query(ctx, `
		SELECT id, tenant_id, name, description, created_at
		FROM subscription_topics
		WHERE tenant_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2`, tenantID, limit)
	if err != nil {
		return nil, fmt.Errorf("database: list topics: %w", normalizeErr(err))
	}
	defer rows.Close()
	var out []SubscriptionTopic
	for rows.Next() {
		var t SubscriptionTopic
		if err := rows.Scan(&t.ID, &t.TenantID, &t.Name, &t.Description, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (db *DB) DeleteTopic(ctx context.Context, tenantID, id string) error {
	tag, err := db.pool.Exec(ctx, `DELETE FROM subscription_topics WHERE tenant_id = $1 AND id = $2`, tenantID, id)
	if err != nil {
		return fmt.Errorf("database: delete topic: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UnsubscribeFromTopic opts email out of topicID for tenantID (idempotent).
func (db *DB) UnsubscribeFromTopic(ctx context.Context, tenantID, topicID, email string) (TopicUnsubscribe, error) {
	key, err := suppression.Normalize(email)
	if err != nil {
		return TopicUnsubscribe{}, fmt.Errorf("database: invalid email: %w", err)
	}
	if _, err := db.GetTopic(ctx, tenantID, topicID); err != nil {
		return TopicUnsubscribe{}, err
	}
	id, err := newID()
	if err != nil {
		return TopicUnsubscribe{}, err
	}
	var out TopicUnsubscribe
	err = db.pool.QueryRow(ctx, `
		INSERT INTO contact_topic_unsubscribes (id, tenant_id, topic_id, email)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (tenant_id, topic_id, email) DO UPDATE SET email = EXCLUDED.email
		RETURNING id, topic_id, email, created_at`,
		id, tenantID, topicID, key,
	).Scan(&out.ID, &out.TopicID, &out.Email, &out.CreatedAt)
	if err != nil {
		return TopicUnsubscribe{}, fmt.Errorf("database: unsubscribe from topic: %w", normalizeErr(err))
	}
	return out, nil
}

// ResubscribeToTopic removes email's opt-out from topicID.
func (db *DB) ResubscribeToTopic(ctx context.Context, tenantID, topicID, email string) error {
	key, err := suppression.Normalize(email)
	if err != nil {
		return fmt.Errorf("database: invalid email: %w", err)
	}
	tag, err := db.pool.Exec(ctx, `
		DELETE FROM contact_topic_unsubscribes
		WHERE tenant_id = $1 AND topic_id = $2 AND email = $3`,
		tenantID, topicID, key)
	if err != nil {
		return fmt.Errorf("database: resubscribe to topic: %w", normalizeErr(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (db *DB) ListTopicUnsubscribes(ctx context.Context, tenantID, topicID string, limit int) ([]TopicUnsubscribe, error) {
	if _, err := db.GetTopic(ctx, tenantID, topicID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := db.pool.Query(ctx, `
		SELECT id, topic_id, email, created_at
		FROM contact_topic_unsubscribes
		WHERE tenant_id = $1 AND topic_id = $2
		ORDER BY created_at DESC, id DESC
		LIMIT $3`, tenantID, topicID, limit)
	if err != nil {
		return nil, fmt.Errorf("database: list topic unsubscribes: %w", normalizeErr(err))
	}
	defer rows.Close()
	var out []TopicUnsubscribe
	for rows.Next() {
		var u TopicUnsubscribe
		if err := rows.Scan(&u.ID, &u.TopicID, &u.Email, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// TopicUnsubscribedForTenant returns the subset of canonical email keys that
// have unsubscribed from topicID for tenantID.
func (db *DB) TopicUnsubscribedForTenant(ctx context.Context, tenantID, topicID string, keys []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if tenantID == "" || topicID == "" || len(keys) == 0 {
		return out, nil
	}
	rows, err := db.pool.Query(ctx, `
		SELECT email FROM contact_topic_unsubscribes
		WHERE tenant_id = $1 AND topic_id = $2 AND email = ANY($3)`,
		tenantID, topicID, keys)
	if err != nil {
		return nil, fmt.Errorf("database: check topic unsubscribes: %w", normalizeErr(err))
	}
	defer rows.Close()
	for rows.Next() {
		var em string
		if err := rows.Scan(&em); err != nil {
			return nil, err
		}
		out[em] = true
	}
	return out, rows.Err()
}
