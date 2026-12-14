-- Strip 'email.complained' before restoring the pre-000041 CHECK constraint.
UPDATE webhook_subscriptions
SET event_types = array_remove(event_types, 'email.complained')
WHERE 'email.complained' = ANY(event_types) AND cardinality(event_types) > 1;
-- webhook_deliveries references subscriptions ON DELETE RESTRICT.
DELETE FROM webhook_deliveries WHERE subscription_id IN (
    SELECT id FROM webhook_subscriptions WHERE event_types = ARRAY['email.complained']::text[]);
DELETE FROM webhook_subscriptions WHERE event_types = ARRAY['email.complained']::text[];

ALTER TABLE webhook_subscriptions DROP CONSTRAINT webhook_subscriptions_event_types_check;
ALTER TABLE webhook_subscriptions ADD CONSTRAINT webhook_subscriptions_event_types_check CHECK (
    cardinality(event_types) > 0 AND
    event_types <@ ARRAY[
        'email.queued','email.delivered','email.delivery_delayed',
        'email.failed','email.bounced','email.suppressed'
    ]::text[]
);
