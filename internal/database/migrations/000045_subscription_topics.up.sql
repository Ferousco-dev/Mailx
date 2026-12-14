-- Subscription topics (Item 15): contacts can unsubscribe from one topic
-- (e.g. newsletter) while still receiving other topics (e.g. receipts).
CREATE TABLE subscription_topics (
    id          TEXT PRIMARY KEY,
    tenant_id   TEXT NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
    name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 128),
    description TEXT NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);

CREATE INDEX idx_subscription_topics_tenant ON subscription_topics (tenant_id, created_at DESC, id DESC);

CREATE TABLE contact_topic_unsubscribes (
    id         TEXT PRIMARY KEY,
    tenant_id  TEXT NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
    topic_id   TEXT NOT NULL REFERENCES subscription_topics(id) ON DELETE CASCADE,
    email      TEXT NOT NULL CHECK (email = lower(email) AND length(email) BETWEEN 3 AND 254),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, topic_id, email)
);

-- Lookups by (tenant_id, topic_id, email) use the UNIQUE index above. This
-- one serves the ON DELETE CASCADE when a topic is deleted.
CREATE INDEX idx_contact_topic_unsubscribes_topic
    ON contact_topic_unsubscribes (topic_id);

ALTER TABLE broadcasts
    ADD COLUMN topic_id TEXT REFERENCES subscription_topics(id) ON DELETE SET NULL;

CREATE INDEX idx_broadcasts_topic ON broadcasts (topic_id) WHERE topic_id IS NOT NULL;

-- The topic a message was sent under, so the worker re-checks topic
-- opt-outs at delivery time, not only when the message is accepted.
ALTER TABLE messages
    ADD COLUMN topic_id TEXT REFERENCES subscription_topics(id) ON DELETE SET NULL;

CREATE INDEX idx_messages_topic ON messages (topic_id) WHERE topic_id IS NOT NULL;
