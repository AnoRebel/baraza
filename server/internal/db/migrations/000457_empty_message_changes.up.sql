/*
What a message was changed to goes with it.

An edit, or a program's update, is an event of its own holding the new text, so
emptying the message left that text in the log. A message is emptied by several
statements — deleted here or by its home, expired, erased, removed with an
application — so a trigger follows them all, as for the files a message lost.

The changes keep their places in the log, as the message does.
*/
CREATE FUNCTION empty_message_changes() RETURNS trigger AS $$
BEGIN
    -- The two conditions name the same message: the first is the expression of
    -- events_refers_to_idx, and the second the key readers of each type use.
    UPDATE events
    SET content = '{}'::jsonb, redacted_at = NEW.redacted_at, redacted_by = NEW.redacted_by
    WHERE type IN ('message.edited', 'message.updated')
      AND COALESCE(content->>'replaces', content->>'updates', content->>'redacts') = NEW.id
      AND NEW.id = CASE type WHEN 'message.edited' THEN content->>'replaces' ELSE content->>'updates' END
      AND room_id = NEW.room_id
      AND redacted_at IS NULL;
    -- What the message offers now, with the text of its last update.
    DELETE FROM message_interactions WHERE event_id = NEW.id;
    -- And what search holds of it, which only a deletion removed before.
    DELETE FROM message_search WHERE event_id = NEW.id;
    RETURN NULL;
END
$$ LANGUAGE plpgsql;

CREATE TRIGGER events_empty_message_changes AFTER UPDATE OF redacted_at ON events
    FOR EACH ROW WHEN (OLD.redacted_at IS NULL AND NEW.redacted_at IS NOT NULL AND NEW.type = 'message.sent')
    EXECUTE FUNCTION empty_message_changes();

/*
And one that comes after its message was emptied is stored empty. The message is
locked while it is asked, so a change and a deletion made at the same moment
wait for each other, and whichever is second sees the first.
*/
CREATE FUNCTION empty_late_message_change() RETURNS trigger AS $$
DECLARE
    named   TEXT := CASE NEW.type WHEN 'message.edited' THEN NEW.content->>'replaces' ELSE NEW.content->>'updates' END;
    emptied TIMESTAMPTZ;
BEGIN
    SELECT redacted_at INTO emptied FROM events WHERE id = named AND room_id = NEW.room_id FOR SHARE;
    IF emptied IS NOT NULL THEN
        NEW.content := '{}'::jsonb;
        NEW.redacted_at := NOW();
        DELETE FROM message_interactions WHERE event_id = named;
    END IF;
    RETURN NEW;
END
$$ LANGUAGE plpgsql;

CREATE TRIGGER events_empty_late_message_change BEFORE INSERT ON events
    FOR EACH ROW WHEN (NEW.type IN ('message.edited', 'message.updated') AND NEW.redacted_at IS NULL)
    EXECUTE FUNCTION empty_late_message_change();

/*
The changes of messages emptied before this. One pass over the changes, each
finding its message by its identifier.

And those naming a message under another type's key as well, which only another
server can have written: no reader agrees with another about what they change,
and the trigger above would not find them.
*/
UPDATE events AS change
SET content = '{}'::jsonb, redacted_at = NOW()
WHERE change.type IN ('message.edited', 'message.updated')
  AND change.redacted_at IS NULL
  AND (CASE change.type
           WHEN 'message.edited' THEN change.content ?| ARRAY['updates', 'redacts']
           ELSE change.content ?| ARRAY['replaces', 'redacts']
       END
       OR EXISTS (
           SELECT 1 FROM events AS message
           WHERE message.id = CASE change.type
                   WHEN 'message.edited' THEN change.content->>'replaces'
                   ELSE change.content->>'updates'
               END
             AND message.room_id = change.room_id
             AND message.redacted_at IS NOT NULL
       ));

DELETE FROM message_interactions USING events
WHERE events.id = message_interactions.event_id AND events.redacted_at IS NOT NULL;

DELETE FROM message_search USING events
WHERE events.id = message_search.event_id AND events.redacted_at IS NOT NULL;
