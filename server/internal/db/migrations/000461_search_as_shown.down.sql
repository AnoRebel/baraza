-- The words stay as they are. Coming back up, every row is checked again.
DROP TRIGGER IF EXISTS events_recheck_changed_message ON events;
DROP FUNCTION IF EXISTS recheck_changed_message();
DROP INDEX IF EXISTS message_search_unchecked_idx;
ALTER TABLE message_search DROP COLUMN IF EXISTS sequence;
