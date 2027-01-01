DROP VIEW IF EXISTS live_push_subscriptions;

ALTER TABLE push_subscriptions
  DROP CONSTRAINT IF EXISTS push_subscriptions_made_with,
  DROP COLUMN IF EXISTS made_before,
  DROP COLUMN IF EXISTS token_id,
  DROP COLUMN IF EXISTS session_id;
