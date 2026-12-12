DROP INDEX IF EXISTS idx_messages_content_unforgotten;
ALTER TABLE messages DROP COLUMN IF EXISTS content_purged_at;
