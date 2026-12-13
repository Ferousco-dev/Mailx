DROP TABLE IF EXISTS deleted_email_hashes;
DROP TABLE IF EXISTS account_deletion_tokens;

DROP INDEX IF EXISTS idx_api_keys_created_by_human;
ALTER TABLE api_keys DROP COLUMN IF EXISTS created_by_human_id;

DROP INDEX IF EXISTS idx_tenants_purge_after;
ALTER TABLE tenants
    DROP CONSTRAINT IF EXISTS tenants_deletion_pair_check,
    DROP COLUMN IF EXISTS purge_after,
    DROP COLUMN IF EXISTS deletion_requested_at;

DROP INDEX IF EXISTS idx_humans_purge_after;
ALTER TABLE humans
    DROP CONSTRAINT IF EXISTS humans_deletion_pair_check,
    DROP COLUMN IF EXISTS purge_after,
    DROP COLUMN IF EXISTS deletion_requested_at;
