package database

import (
	"context"
	"encoding/json"
	"fmt"
)

// TestOutcome is the simulated result for one reserved @test.mailx.dev
// recipient of a message.
type TestOutcome struct {
	Recipient string // address as given (brackets optional)
	Outcome   string // "delivered", "bounced" or "complained"
}

// RecordTestOutcome is RecordTestOutcomes for a single recipient.
func (db *DB) RecordTestOutcome(ctx context.Context, messageID, outcome, recipient string) error {
	return db.RecordTestOutcomes(ctx, messageID, []TestOutcome{{Recipient: recipient, Outcome: outcome}})
}

// RecordTestOutcomes records synthetic terminal outcomes for reserved
// @test.mailx.dev recipients without any network/SMTP activity (Item 14),
// each recipient getting its own outcome, all in one transaction. Rows the
// worker already marked suppressed are left alone. The message is delivered
// if any recipient was delivered, otherwise bounced. Idempotent once the
// message is terminal. Never adds test addresses to suppressions so
// developers can test bounces and complaints repeatedly.
func (db *DB) RecordTestOutcomes(ctx context.Context, messageID string, outcomes []TestOutcome) error {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("database: begin record test outcome: %w", normalizeErr(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tenantID string
	var current MessageStatus
	if err := tx.QueryRow(ctx, `SELECT tenant_id, status FROM messages WHERE id = $1 FOR UPDATE`, messageID).Scan(&tenantID, &current); err != nil {
		return fmt.Errorf("database: lock message for test outcome: %w", normalizeErr(err))
	}
	if terminalMessageStatus(current) {
		return nil // idempotent replay
	}

	appendEv := func(evType EventType, meta map[string]any) error {
		eid, err := newID()
		if err != nil {
			return err
		}
		raw, err := json.Marshal(meta)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO events (id, tenant_id, message_id, event_type, metadata)
			VALUES ($1, $2, $3, $4, $5::jsonb)`,
			eid, tenantID, messageID, evType, raw)
		return err
	}

	const rcptMatch = `message_id = $1 AND lower(btrim(address, '<>')) = lower(btrim($2, '<>')) AND status <> 'suppressed'`
	anyDelivered := false
	for _, o := range outcomes {
		recipient := o.Recipient
		switch o.Outcome {
		case "bounced":
			if _, err := tx.Exec(ctx, `
				UPDATE recipients SET status = 'failed', feedback_status = 'bounced',
					feedback_at = now(), feedback_enhanced_status = '5.1.1', updated_at = now()
				WHERE `+rcptMatch, messageID, recipient); err != nil {
				return fmt.Errorf("database: mark test recipient bounced: %w", normalizeErr(err))
			}
			if err := appendEv(EventBounced, map[string]any{
				"test_mode":       true,
				"recipient":       recipient,
				"enhanced_status": "5.1.1",
			}); err != nil {
				return fmt.Errorf("database: append test bounced event: %w", normalizeErr(err))
			}

		case "complained":
			anyDelivered = true
			if _, err := tx.Exec(ctx, `
				UPDATE recipients SET status = 'delivered', feedback_status = 'complained',
					feedback_at = now(), updated_at = now()
				WHERE `+rcptMatch, messageID, recipient); err != nil {
				return fmt.Errorf("database: mark test recipient complained: %w", normalizeErr(err))
			}
			if err := appendEv(EventDelivered, map[string]any{"test_mode": true, "recipient": recipient}); err != nil {
				return fmt.Errorf("database: append test delivered event: %w", normalizeErr(err))
			}
			if err := appendEv(EventComplained, map[string]any{"test_mode": true, "recipient": recipient}); err != nil {
				return fmt.Errorf("database: append test complained event: %w", normalizeErr(err))
			}

		default: // "delivered"
			anyDelivered = true
			if _, err := tx.Exec(ctx, `
				UPDATE recipients SET status = 'delivered', updated_at = now() WHERE `+rcptMatch, messageID, recipient); err != nil {
				return fmt.Errorf("database: mark test recipient delivered: %w", normalizeErr(err))
			}
			if err := appendEv(EventDelivered, map[string]any{"test_mode": true, "recipient": recipient}); err != nil {
				return fmt.Errorf("database: append test delivered event: %w", normalizeErr(err))
			}
		}
	}
	if anyDelivered {
		if _, err := tx.Exec(ctx, `
			UPDATE messages SET status = 'delivered', delivered_at = now(), updated_at = now() WHERE id = $1`, messageID); err != nil {
			return fmt.Errorf("database: mark test message delivered: %w", normalizeErr(err))
		}
	} else if _, err := tx.Exec(ctx, `
		UPDATE messages SET status = 'bounced', updated_at = now() WHERE id = $1`, messageID); err != nil {
		return fmt.Errorf("database: mark test message bounced: %w", normalizeErr(err))
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("database: commit test outcome: %w", normalizeErr(err))
	}
	return nil
}
