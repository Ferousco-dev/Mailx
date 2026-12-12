-- v0.48 deliver and forget. MailX keeps a message's content (raw MIME on
-- disk, plus subject and From header here) only while it is in flight. Once
-- the message reaches a terminal status the content is deleted and this
-- column records when. NULL on a terminal row means "still to be forgotten";
-- the sweep finds those through the partial index below.
ALTER TABLE messages ADD COLUMN content_purged_at TIMESTAMPTZ;

CREATE INDEX idx_messages_content_unforgotten
    ON messages (updated_at)
    WHERE content_purged_at IS NULL
      AND status IN ('delivered','failed','bounced','suppressed');
