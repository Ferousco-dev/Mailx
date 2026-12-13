-- One-click unsubscribe event and webhook support (RFC 8058).
ALTER TABLE events DROP CONSTRAINT events_event_type_check;
ALTER TABLE events ADD CONSTRAINT events_event_type_check
    CHECK (event_type IN (
        'queued','delivery_attempted','delivered','deferred','bounced',
        'failed','suppressed','complained','opened','clicked','unsubscribed'
    ));

-- Single-use-safe deduplication: at most one unsubscribed event per
-- (message_id, recipient) so concurrent or repeated clicks/POSTs never emit
-- duplicate events or webhooks.
CREATE UNIQUE INDEX IF NOT EXISTS uq_events_message_unsubscribed
    ON events (message_id, (metadata->>'recipient'))
    WHERE event_type = 'unsubscribed';

ALTER TABLE webhook_subscriptions DROP CONSTRAINT webhook_subscriptions_event_types_check;
ALTER TABLE webhook_subscriptions ADD CONSTRAINT webhook_subscriptions_event_types_check CHECK (
    cardinality(event_types) > 0 AND
    event_types <@ ARRAY[
        'email.queued','email.delivered','email.delivery_delayed',
        'email.failed','email.bounced','email.suppressed',
        'email.complained','email.unsubscribed'
    ]::text[]
);
