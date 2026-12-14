UPDATE webhook_subscriptions
SET event_types = array_remove(event_types, 'email.unsubscribed')
WHERE 'email.unsubscribed' = ANY(event_types) AND cardinality(event_types) > 1;
DELETE FROM webhook_deliveries
WHERE subscription_id IN (
    SELECT id FROM webhook_subscriptions WHERE event_types = ARRAY['email.unsubscribed']::text[]
);
DELETE FROM webhook_subscriptions WHERE event_types = ARRAY['email.unsubscribed']::text[];

ALTER TABLE webhook_subscriptions DROP CONSTRAINT webhook_subscriptions_event_types_check;
ALTER TABLE webhook_subscriptions ADD CONSTRAINT webhook_subscriptions_event_types_check CHECK (
    cardinality(event_types) > 0 AND
    event_types <@ ARRAY[
        'email.queued','email.delivered','email.delivery_delayed',
        'email.failed','email.bounced','email.suppressed','email.complained'
    ]::text[]
);

DROP INDEX IF EXISTS uq_events_message_unsubscribed;
DELETE FROM events WHERE event_type = 'unsubscribed';
ALTER TABLE events DROP CONSTRAINT events_event_type_check;
ALTER TABLE events ADD CONSTRAINT events_event_type_check
    CHECK (event_type IN (
        'queued','delivery_attempted','delivered','deferred','bounced',
        'failed','suppressed','complained','opened','clicked'
    ));
