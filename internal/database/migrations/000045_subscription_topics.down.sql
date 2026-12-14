ALTER TABLE messages DROP COLUMN IF EXISTS topic_id;
ALTER TABLE broadcasts DROP COLUMN IF EXISTS topic_id;
DROP TABLE IF EXISTS contact_topic_unsubscribes;
DROP TABLE IF EXISTS subscription_topics;
