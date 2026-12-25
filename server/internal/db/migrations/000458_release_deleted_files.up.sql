/*
Bytes that may be left in storage once a file's record is gone.

The record is the only thing that says where the bytes are, and it goes first:
a removal that failed, or a server that stopped between the two, left them
there for good, as did a conversation deleted with its files. Every record that
goes now queues its bytes in the transaction that removes it, and a key leaves
the queue once its bytes are gone or something else is found to use them.

A key queued already is written again rather than passed over, so that whoever
is taking it off the queue is seen to be doing so.
*/
CREATE FUNCTION queue_attachment_bytes() RETURNS trigger AS $$
BEGIN
    INSERT INTO storage_deletions (key)
    SELECT DISTINCT key FROM unnest(ARRAY[OLD.storage_key, OLD.preview_key]) AS held (key) WHERE key <> ''
    ORDER BY key
    ON CONFLICT (key) DO UPDATE SET queued_at = now();
    RETURN NULL;
END
$$ LANGUAGE plpgsql;

CREATE TRIGGER attachments_queue_bytes AFTER DELETE ON attachments
    FOR EACH ROW EXECUTE FUNCTION queue_attachment_bytes();
