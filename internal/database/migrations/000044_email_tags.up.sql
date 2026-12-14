-- Email tags: key/value labels stored with messages, filterable on list,
-- and included in webhook payloads.
CREATE TABLE message_tags (
    message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    tenant_id  TEXT NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
    name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 128),
    value      TEXT NOT NULL CHECK (length(value) BETWEEN 1 AND 128),
    PRIMARY KEY (message_id, name)
);

CREATE INDEX idx_message_tags_tenant_lookup
    ON message_tags (tenant_id, name, value, message_id);
