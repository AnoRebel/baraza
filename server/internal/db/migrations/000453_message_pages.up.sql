-- Finding the edits, updates and deletions that apply to a page of messages
-- looks them up by the message they refer to, which no column holds. A hash,
-- since only equality is asked for and a name from another server may be longer
-- than an ordered index holds.
CREATE INDEX events_refers_to_idx
    ON events USING hash ((COALESCE(content->>'replaces', content->>'updates', content->>'redacts')))
    WHERE type IN ('message.edited', 'message.updated', 'message.deleted');
