-- Nothing would know of the pictures once their keys are gone.
INSERT INTO storage_deletions (key)
SELECT chat_background_key FROM users WHERE chat_background_key IS NOT NULL
ON CONFLICT DO NOTHING;

DROP TRIGGER IF EXISTS users_queue_old_chat_background ON users;
DROP FUNCTION IF EXISTS queue_old_chat_background();
ALTER TABLE users
  DROP COLUMN IF EXISTS chat_background_size,
  DROP COLUMN IF EXISTS chat_background_type,
  DROP COLUMN IF EXISTS chat_background_key,
  DROP COLUMN IF EXISTS chat_look;
