/*
Messages deleted on another server, whose words were kept here.

A deletion that arrived from a room's home was stored and shown, and removed the
message's files, but left what the message said. It is emptied now, by the rule
the server follows from here on (FollowForeignDeletions): only a message of the
same room as its deletion, and only where the room's home signed the deletion or
the message's own sender did.

A message deleted here was emptied when it was deleted, so nothing sent on this
server changes.
*/
CREATE TEMPORARY TABLE emptied_here ON COMMIT DROP AS
SELECT DISTINCT message.id
FROM events AS deletion
JOIN rooms ON rooms.id = deletion.room_id
JOIN events AS message ON message.id = deletion.content->>'redacts' AND message.room_id = deletion.room_id
WHERE deletion.type = 'message.deleted'
  AND message.redacted_at IS NULL
  AND message.type IN ('message.sent', 'message.edited')
  AND (lower(deletion.origin_server) = lower(rooms.home_server)
       OR lower(deletion.sender_address) = lower(message.sender_address));

UPDATE events SET content = '{}'::jsonb, redacted_at = NOW()
WHERE id IN (SELECT id FROM emptied_here);

DELETE FROM message_search WHERE event_id IN (SELECT id FROM emptied_here);

-- A file recorded again after the deletion, by the message arriving again. Let
-- go of rather than deleted: the sweep of files on no message removes it, and
-- its bytes with it if nothing else uses them.
UPDATE attachments SET event_id = NULL WHERE event_id IN (SELECT id FROM emptied_here);

DROP TABLE emptied_here;
