-- Audit H2: webhook.EventTypes allows 'email.complained' and migration 000015
-- added 'complained' to events_event_type_check, but webhook_subscriptions'
-- CHECK constraint was never updated to include 'email.complained'.
ALTER TABLE webhook_subscriptions DROP CONSTRAINT webhook_subscriptions_event_types_check;
ALTER TABLE webhook_subscriptions ADD CONSTRAINT webhook_subscriptions_event_types_check CHECK (
    cardinality(event_types) > 0 AND
    event_types <@ ARRAY[
        'email.queued','email.delivered','email.delivery_delayed',
        'email.failed','email.bounced','email.suppressed','email.complained'
    ]::text[]
);
