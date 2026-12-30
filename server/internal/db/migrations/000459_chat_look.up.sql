/*
How somebody chose to have their own chats look.

The choices are read and written whole, and only by their owner's clients. The
picture behind the chats is beside them rather than in them, because the server
has to find its file: its key is new with every picture and is the only record
of where that is, and its size counts towards what its owner stores. Null while
there is none. A picture replaced, removed, or whose account is erased leaves
its file queued for deletion, by trigger, so none of those paths can forget it.
*/
ALTER TABLE users
  ADD COLUMN chat_look JSONB NOT NULL DEFAULT '{}',
  ADD COLUMN chat_background_key  TEXT,
  ADD COLUMN chat_background_type TEXT,
  ADD COLUMN chat_background_size BIGINT;

CREATE FUNCTION queue_old_chat_background() RETURNS trigger AS $$
BEGIN
    IF OLD.chat_background_key IS NOT NULL
       AND (TG_OP = 'DELETE' OR NEW.chat_background_key IS DISTINCT FROM OLD.chat_background_key) THEN
        INSERT INTO storage_deletions (key) VALUES (OLD.chat_background_key) ON CONFLICT DO NOTHING;
    END IF;
    RETURN NULL;
END
$$ LANGUAGE plpgsql;

CREATE TRIGGER users_queue_old_chat_background AFTER UPDATE OF chat_background_key OR DELETE ON users
    FOR EACH ROW EXECUTE FUNCTION queue_old_chat_background();
