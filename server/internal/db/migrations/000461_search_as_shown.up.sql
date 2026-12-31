/*
Which words of a message search holds.

A message's words come from the message or from the last edit or update of it,
and sequence is the place in the conversation of whichever that is, so an earlier
change never replaces a later one. NULL says it is not known whether the words
are the ones the conversation shows: the server reads the message again and
corrects them (search.Service.CatchUp).

Nothing here touches events, which the next migration does: a deletion on another
node holds that table and goes on to this one.
*/
ALTER TABLE message_search ADD COLUMN sequence BIGINT;

-- For finding those, newest first, and for finding out at once that there are none.
CREATE INDEX message_search_unchecked_idx ON message_search (sent_at DESC, event_id DESC)
    WHERE sequence IS NULL;
