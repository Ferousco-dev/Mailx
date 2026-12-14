-- Audit M14: add missing indexes supporting cascading deletes and retention purges.
CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_tenant_event
    ON webhook_deliveries (tenant_id, event_id);

CREATE INDEX IF NOT EXISTS idx_suppressions_message_id
    ON suppressions (message_id)
    WHERE message_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_feedback_recipient_id
    ON feedback (recipient_id);
