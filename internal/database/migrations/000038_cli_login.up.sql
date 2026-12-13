-- Browser login for the CLI (DEC-260), the OAuth device flow (RFC 8628)
-- shape. The CLI holds device_code (only its SHA-256 is stored); the person
-- types or follows user_code in the browser, signs in and approves. The API
-- key is minted only when the CLI collects it, so no key is ever stored here.
CREATE TABLE cli_logins (
    id               TEXT PRIMARY KEY,
    device_code_hash BYTEA NOT NULL UNIQUE,
    user_code        TEXT NOT NULL UNIQUE CHECK (user_code ~ '^[A-Z]{8}$'),
    client_name      TEXT NOT NULL CHECK (length(client_name) BETWEEN 1 AND 64),
    status           TEXT NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending', 'approved', 'denied', 'consumed')),
    tenant_id        TEXT REFERENCES tenants(id) ON DELETE CASCADE,
    human_id         TEXT REFERENCES humans(id) ON DELETE CASCADE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at       TIMESTAMPTZ NOT NULL,
    approved_at      TIMESTAMPTZ,
    consumed_at      TIMESTAMPTZ,
    last_polled_at   TIMESTAMPTZ,
    CHECK (status <> 'approved' OR (tenant_id IS NOT NULL AND human_id IS NOT NULL))
);
CREATE INDEX idx_cli_logins_expires ON cli_logins (expires_at);
