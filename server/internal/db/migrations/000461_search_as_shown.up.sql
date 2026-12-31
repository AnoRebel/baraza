/*
Which words of a message search holds.

A message's words come from the message or from the last edit or update of it,
and sequence is the place in the conversation of whichever that is, so an earlier
change never replaces a later one. NULL says it is not known whether the words
are the ones the conversation shows: the server reads the message again and
corrects them (search.Service.CatchUp).
*/
ALTER TABLE message_search ADD COLUMN sequence BIGINT;

-- For finding those, newest first, and for finding out at once that there are none.
CREATE INDEX message_search_unchecked_idx ON message_search (sent_at DESC, event_id DESC)
    WHERE sequence IS NULL;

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
