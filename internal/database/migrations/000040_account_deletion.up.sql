-- Account deletion with 30-day grace period, single-use email undo tokens,
-- permanent email-hash reservation after purge, and API key creator tracking.
ALTER TABLE humans
    ADD COLUMN deletion_requested_at TIMESTAMPTZ,
    ADD COLUMN purge_after TIMESTAMPTZ,
    ADD CONSTRAINT humans_deletion_pair_check CHECK ((deletion_requested_at IS NULL) = (purge_after IS NULL));

CREATE INDEX idx_humans_purge_after ON humans (purge_after) WHERE purge_after IS NOT NULL;

ALTER TABLE tenants
    ADD COLUMN deletion_requested_at TIMESTAMPTZ,
    ADD COLUMN purge_after TIMESTAMPTZ,
    ADD CONSTRAINT tenants_deletion_pair_check CHECK ((deletion_requested_at IS NULL) = (purge_after IS NULL));

CREATE INDEX idx_tenants_purge_after ON tenants (purge_after) WHERE purge_after IS NOT NULL;

ALTER TABLE api_keys
    ADD COLUMN created_by_human_id TEXT REFERENCES humans(id) ON DELETE SET NULL;

CREATE INDEX idx_api_keys_created_by_human
    ON api_keys (created_by_human_id)
    WHERE created_by_human_id IS NOT NULL AND revoked_at IS NULL;

-- Single-use undo tokens emailed when a person requests account deletion.
-- Valid until purge_after (30 days); deleted automatically if the human is purged.
CREATE TABLE account_deletion_tokens (
    id         TEXT PRIMARY KEY,
    human_id   TEXT NOT NULL REFERENCES humans(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    used_at    TIMESTAMPTZ
);

CREATE UNIQUE INDEX idx_account_deletion_tokens_hash ON account_deletion_tokens (token_hash);
CREATE INDEX idx_account_deletion_tokens_human ON account_deletion_tokens (human_id) WHERE used_at IS NULL;

-- Permanent SHA-256 hashes of normalized emails from purged accounts so a
-- deleted account's email address can never be registered again without
-- retaining the plaintext email address.
CREATE TABLE deleted_email_hashes (
    email_hash TEXT PRIMARY KEY,
    deleted_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
