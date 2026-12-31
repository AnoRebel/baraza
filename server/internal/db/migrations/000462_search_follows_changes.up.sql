/*
Storing a change of a message says that its words are to be read again. The
server does so straight away; where that fails, or the change was stored by a
node still running the release before this one, the row says that it is left to
do.
*/
CREATE FUNCTION recheck_changed_message() RETURNS trigger AS $$
BEGIN
    UPDATE message_search SET sequence = NULL
    WHERE event_id = CASE NEW.type WHEN 'message.edited' THEN NEW.content->>'replaces' ELSE NEW.content->>'updates' END
      AND room_id = NEW.room_id
      AND sequence IS NOT NULL;
    RETURN NULL;
END
$$ LANGUAGE plpgsql;

CREATE TRIGGER events_recheck_changed_message AFTER INSERT ON events
    FOR EACH ROW WHEN (NEW.type IN ('message.edited', 'message.updated') AND NEW.redacted_at IS NULL)
    EXECUTE FUNCTION recheck_changed_message();

/*
And a change that is emptied while its message stays takes its words out of
search with it, in the same transaction. What the conversation shows instead is
read again, as above. A later change's words are not these, and stay.

The message is held while this is done, as it is while it is indexed: whoever
had read the words of the change has written them by then, and whoever comes
after reads the message without it. Whoever empties a change holds its message
before the change itself (HoldMessagesOf), so that this waits for nobody: a
deletion of the message holds that first and then its changes.
*/
CREATE FUNCTION forget_emptied_change() RETURNS trigger AS $$
DECLARE
    named TEXT := CASE OLD.type WHEN 'message.edited' THEN OLD.content->>'replaces' ELSE OLD.content->>'updates' END;
BEGIN
    PERFORM 1 FROM events WHERE id = named AND room_id = OLD.room_id AND redacted_at IS NULL FOR SHARE;
    -- One emptied with its message goes with the message's row.
    IF FOUND THEN
        UPDATE message_search SET body = '', sequence = NULL
        WHERE event_id = named AND (sequence IS NULL OR sequence = OLD.sequence);
    END IF;
    RETURN NULL;
END
$$ LANGUAGE plpgsql;

CREATE TRIGGER events_forget_emptied_change AFTER UPDATE OF redacted_at ON events
    FOR EACH ROW WHEN (OLD.redacted_at IS NULL AND NEW.redacted_at IS NOT NULL
        AND NEW.type IN ('message.edited', 'message.updated'))
    EXECUTE FUNCTION forget_emptied_change();
