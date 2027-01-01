-- name: CreateAttachment :one
INSERT INTO attachments (
    id, storage_key, uploader_id, uploader_address, room_id,
    filename, content_type, size_bytes,
    preview_key, preview_type, preview_width, preview_height, width, height,
    caption, animated
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
RETURNING *;

-- name: GetAttachment :one
SELECT * FROM attachments WHERE id = $1;

-- name: ListAttachmentsForEvent :many
SELECT * FROM attachments
WHERE event_id = $1
ORDER BY created_at;

-- Binds an attachment to the message that carries it.
--
-- Scoped to the uploader and to attachments not already attached, so one
-- person cannot claim another's upload, and an attachment cannot be moved
-- between messages after the fact.
--
-- Its caption becomes the one in the message, which may have been masked or
-- read before the uploader last changed it: what is kept beside the message
-- says what the message says.
-- name: AttachToEvent :execrows
UPDATE attachments
SET event_id = $1,
    caption = COALESCE((
        SELECT COALESCE(file->>'caption', '')
        FROM events e, jsonb_array_elements(e.content->'attachments') file
        WHERE e.id = $1 AND file->>'id' = attachments.id::text
        LIMIT 1
    ), caption)
WHERE attachments.id = ANY(@attachment_ids::uuid[])
  AND attachments.uploader_id = $2
  AND attachments.room_id = $3
  AND attachments.event_id IS NULL;

-- name: DeleteAttachment :execrows
DELETE FROM attachments WHERE id = $1;

-- Holds a file, so that nothing can start using it before it is deleted.
-- name: LockAttachment :one
SELECT id FROM attachments WHERE id = $1 FOR UPDATE;

-- Deletes a file unless an event or a scheduled message needs it, asked again
-- here because either can have begun to since the caller looked.
-- name: DeleteUnheldAttachment :one
DELETE FROM attachments WHERE attachments.id = $1
  AND NOT EXISTS (SELECT 1 FROM calendar_events covers WHERE covers.cover_attachment_id = attachments.id)
  AND NOT EXISTS (
      SELECT 1 FROM scheduled_messages waiting
      WHERE attachments.id = ANY(waiting.attachment_ids)
        AND waiting.sender_id = attachments.uploader_id
        AND waiting.sent_event_id IS NULL AND waiting.failed_reason = ''
  )
RETURNING event_id;

-- Remembers that a file was deleted from a message that stays. Waits for a
-- deletion of the message itself, which leaves nothing to remember.
-- name: RememberRemovedFile :exec
INSERT INTO removed_files (event_id, file_group)
SELECT id, @file_group::text FROM events WHERE id = @event_id AND redacted_at IS NULL FOR SHARE
ON CONFLICT (event_id, file_group) DO UPDATE SET files = removed_files.files + 1;

-- name: ListRemovedFiles :many
SELECT file_group, files FROM removed_files WHERE event_id = $1 ORDER BY file_group;

-- Holds a message while its files are recorded, saying whether it was deleted,
-- so that two deliveries of it at once do not both record them.
-- name: LockMessageForFiles :one
SELECT (redacted_at IS NOT NULL)::boolean AS deleted FROM events WHERE id = $1 FOR NO KEY UPDATE;

-- Holds one stored object until this transaction ends, against being removed
-- while a record that points at it is made, and against such a record being
-- made while it is removed.
-- name: LockStoredObject :exec
SELECT pg_advisory_xact_lock(hashtextextended('attachment:' || @key::text, 0));

-- Whether a message its uploader has still to send holds a file, decided as
-- ListFiles decides it.
-- name: IsAttachmentScheduled :one
SELECT EXISTS (
    SELECT 1 FROM scheduled_messages s
    WHERE s.sender_id = @uploader_id::uuid AND @attachment_id::uuid = ANY(s.attachment_ids)
      AND s.sent_event_id IS NULL AND s.failed_reason = ''
);

-- Whether any file still points at a stored object, as its bytes or as its
-- preview's, or anybody has it as their picture or behind their chats, so the
-- object is only removed once none does.
-- name: StoredObjectInUse :one
SELECT (EXISTS (SELECT 1 FROM attachments WHERE storage_key = @key::text)
     OR EXISTS (SELECT 1 FROM attachments WHERE preview_key = @key::text)
     OR EXISTS (SELECT 1 FROM users WHERE avatar_key = @key::text OR chat_background_key = @key::text))::boolean AS in_use;

-- Deletes files that never became part of a message, oldest first. Decided and
-- deleted at once, and passing over one somebody else holds, so a file that is
-- being sent is not taken for one that was not.
-- name: DeleteOrphanedAttachments :many
WITH orphans AS MATERIALIZED (
SELECT attachments.id FROM attachments
WHERE attachments.event_id IS NULL AND attachments.created_at < $1
  -- An event's cover is held by the event rather than by a message.
  AND NOT EXISTS (SELECT 1 FROM calendar_events covers WHERE covers.cover_attachment_id = attachments.id)
  -- And a file on its uploader's scheduled message is waiting to be sent,
  -- however long that is. A message being sent has neither gone nor failed yet,
  -- so it counts; one that failed cannot be sent again, so it does not.
  AND NOT EXISTS (
      SELECT 1 FROM scheduled_messages waiting
      WHERE attachments.id = ANY(waiting.attachment_ids)
        AND waiting.sender_id = attachments.uploader_id
        AND waiting.sent_event_id IS NULL AND waiting.failed_reason = ''
  )
ORDER BY attachments.created_at
LIMIT $2
FOR UPDATE SKIP LOCKED
)
DELETE FROM attachments USING orphans WHERE attachments.id = orphans.id
RETURNING attachments.storage_key, attachments.preview_key;

-- Deletes files left on messages that were deleted or have expired: whatever
-- removed the message removes its files next, and may be stopped before it has.
-- name: DeleteAttachmentsOfDeletedMessages :many
WITH left_behind AS MATERIALIZED (
SELECT attachments.id FROM attachments
JOIN events ON events.id = attachments.event_id
WHERE events.redacted_at IS NOT NULL
LIMIT $1
FOR UPDATE OF attachments SKIP LOCKED
)
DELETE FROM attachments USING left_behind WHERE attachments.id = left_behind.id
RETURNING attachments.storage_key, attachments.preview_key;

-- name: SetAttachmentCaption :execrows
-- Scoped to the uploader and to attachments not yet sent: a caption is written
-- while composing, and a message already sent is not edited this way.
UPDATE attachments
SET caption = $3
WHERE id = $1 AND uploader_id = $2 AND event_id IS NULL;

-- name: TotalAttachmentBytes :one
-- Storage in use, for the operator's capacity limit.
--
-- Counted by distinct stored object rather than by attachment: the same file
-- sent twice occupies one place, so charging it twice would refuse uploads
-- against space that is not being used.
-- A file from another server counts once its bytes have been copied here, and
-- not before: until then it occupies nothing.
-- The pictures people put behind their chats are counted with the files.
SELECT (COALESCE(SUM(size_bytes), 0)
    + (SELECT COALESCE(SUM(chat_background_size), 0) FROM users))::bigint
FROM (
    SELECT DISTINCT ON (storage_key) storage_key, size_bytes FROM attachments
    WHERE origin_server IS NULL OR fetched_at IS NOT NULL
) AS unique_objects;

-- name: StorageByConversation :many
-- What the files in each conversation occupy, largest first. A file sent twice
-- in one is stored once, and so counted once; one from another server counts
-- as TotalAttachmentBytes decides it.
SELECT rooms.id, rooms.name, rooms.kind, held.bytes, held.files
FROM (
    SELECT room_id, SUM(size_bytes)::bigint AS bytes, count(*) AS files
    FROM (
        SELECT DISTINCT ON (room_id, storage_key) room_id, storage_key, size_bytes FROM attachments
        WHERE origin_server IS NULL OR fetched_at IS NOT NULL
    ) AS unique_objects
    GROUP BY room_id
) AS held
JOIN rooms ON rooms.id = held.room_id
ORDER BY held.bytes DESC, rooms.id
LIMIT @max_rows::integer OFFSET @skip::integer;

-- name: StorageByPerson :many
-- The same for each person's files, wherever they sent them. Somebody without
-- an account here is known by address alone. The picture behind somebody's
-- chats takes room, but is private, so it is not one of the files counted.
SELECT held.uploader_id, held.address::text AS address,
       COALESCE(users.username, '')::text AS username,
       COALESCE(users.display_name, '')::text AS display_name,
       held.bytes, held.files
FROM (
    SELECT uploader_id, address, SUM(size_bytes)::bigint AS bytes, count(storage_key) AS files
    FROM (
        SELECT DISTINCT ON (uploader_id, address, storage_key) uploader_id, address, storage_key, size_bytes
        FROM (
            SELECT uploader_id, storage_key, size_bytes,
                   CASE WHEN uploader_id IS NULL THEN uploader_address ELSE '' END AS address
            FROM attachments
            WHERE origin_server IS NULL OR fetched_at IS NOT NULL
        ) AS stored
        UNION ALL
        SELECT id, '', NULL, chat_background_size FROM users WHERE chat_background_size IS NOT NULL
    ) AS unique_objects
    GROUP BY uploader_id, address
) AS held
LEFT JOIN users ON users.id = held.uploader_id
ORDER BY held.bytes DESC, held.uploader_id, held.address
LIMIT @max_rows::integer OFFSET @skip::integer;

-- name: MarkAttachmentSensitive :execrows
-- Marks media so viewers see it obscured until they choose otherwise.
--
-- A moderator's mark overwrites an uploader's; an uploader's does not
-- overwrite a moderator's. Expressed here rather than in Go so the rule holds
-- for every caller, and so two people marking at once cannot interleave into
-- the weaker outcome.
UPDATE attachments
SET sensitive_by = $2, sensitive_source = $3
WHERE id = $1
  AND (sensitive_source IS DISTINCT FROM 'moderator' OR $3 = 'moderator');

-- name: UnmarkAttachmentSensitive :execrows
-- Removes a mark.
--
-- Scoped by who may: an uploader may undo their own mark and an automatic one
-- on their own file, but not a moderator's — otherwise marking would be
-- advisory, and the people most likely to post something unwelcome would be
-- exactly the people able to unmark it.
UPDATE attachments
SET sensitive_by = NULL, sensitive_source = NULL
WHERE id = $1
  AND (
    -- A moderator may lift any mark.
    @as_moderator::boolean
    -- An uploader may lift their own, and an automatic one on their own file.
    OR (uploader_id = @actor_id::uuid AND sensitive_source <> 'moderator')
  );

-- Records a file a member of another server sent, from the description its
-- message carries. The bytes are not here yet; fetched_at stays empty until
-- somebody opens it and they are copied.
-- name: CreateRemoteAttachment :one
INSERT INTO attachments (
    id, storage_key, uploader_address, room_id, event_id,
    filename, content_type, size_bytes, width, height, caption, origin_server
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING *;

-- The file a sent message in a room carries, by its digest: what a peer asks
-- for. A copy held here is preferred over a description of one not yet copied.
-- Not one whose message was deleted or has expired, which waits to be removed.
-- name: RoomFileByKey :one
SELECT * FROM attachments
WHERE attachments.room_id = $1 AND attachments.storage_key = $2
  AND EXISTS (SELECT 1 FROM events e WHERE e.id = attachments.event_id AND e.redacted_at IS NULL)
  AND NOT EXISTS (SELECT 1 FROM message_lifetimes l WHERE l.event_id = attachments.event_id AND l.expires_at <= now())
ORDER BY (origin_server IS NULL OR fetched_at IS NOT NULL) DESC, created_at
LIMIT 1;

-- Every description of a file from elsewhere becomes a copy once its bytes are
-- here, whichever room it was opened in: the bytes are the same bytes.
-- name: MarkRemoteAttachmentsFetched :execrows
UPDATE attachments
SET fetched_at = now(),
    content_type = @content_type,
    animated = @animated,
    width = COALESCE(sqlc.narg(width), width),
    height = COALESCE(sqlc.narg(height), height),
    preview_key = sqlc.narg(preview_key),
    preview_type = sqlc.narg(preview_type),
    preview_width = sqlc.narg(preview_width),
    preview_height = sqlc.narg(preview_height)
WHERE storage_key = @storage_key AND origin_server IS NOT NULL;

-- name: ListAttachmentsForEvents :many
-- The files carried by a set of messages, so expiring the messages can remove
-- them too.
SELECT * FROM attachments WHERE event_id = ANY(@event_ids::text[]);

-- name: ListFiles :many
/*
The files in a conversation, of one uploader, or all of them, a page at a time.
Given one file, that file alone, where the list would have it.

One query for all three, so what may be shown is decided in one place. Its
conditions on parameters alone are settled when it is planned, which leaves a
plain walk along the index for the scope and order asked for; ORDER BY too,
where the order not asked for becomes a constant. That needs it planned with
its parameters each time, which attachments.List sees to.

Stored leaves out files from other servers that have not been copied here, which
take no space.

state is the first of these that is true:
  disappearing  on a message whose timer starts when it is read, before all
                else, so nothing shows what the message keeps back
  cover         an event's cover, whether or not it was also sent
  sent          on any other message
  scheduled     held by a message its uploader has still to send
  unsent        none of these

in_use is whether an event or a scheduled message needs the file, whatever its
state says, so that it cannot be deleted.

seen is whether the reader has seen the message the file is on, or sent it.

For a panel, only files on a message the reader could open there: not deleted
or expired, as ExpireMessagesByLifetime decides it but without waiting for the
sweep, and not on a timer that starts when it is read, which listing the file
would get round.

Hiding blocked people hides the files in a thread one of them started too,
whoever posted them: rooms.Thread does not open that thread for the reader.

The type is decided in the order attachments.Kind decides it, from lists it
supplies. Names and types are lowered as Go lowers them, whatever the
database's own locale would do: ASCII, and the two other letters whose lower
case is ASCII.
*/
SELECT sqlc.embed(a),
       e.thread_root_id,
       (CASE
           WHEN EXISTS (
               SELECT 1 FROM message_lifetimes l
               WHERE l.event_id = a.event_id AND l.kind IN ('once_seen', 'after_seeing')
           ) THEN 'disappearing'
           WHEN used.as_cover THEN 'cover'
           WHEN a.event_id IS NOT NULL THEN 'sent'
           WHEN used.in_scheduled THEN 'scheduled'
           ELSE 'unsent'
       END)::text AS state,
       (used.as_cover OR used.in_scheduled)::boolean AS in_use,
       (COALESCE(e.sender_id = @reader_id::uuid, false) OR EXISTS (
           SELECT 1 FROM message_views v WHERE v.event_id = a.event_id AND v.viewer_id = @reader_id::uuid
       ))::boolean AS seen,
       -- Somebody without an account here is known by address alone.
       (SELECT count(*) FROM attachments same
        WHERE same.storage_key = a.storage_key
          AND same.uploader_id IS NOT DISTINCT FROM a.uploader_id
          AND (a.uploader_id IS NOT NULL OR same.uploader_address = a.uploader_address)
       )::bigint AS copies
FROM attachments a
CROSS JOIN LATERAL (
    SELECT lower(translate(a.content_type, 'İK', 'ik') COLLATE "C") AS content_type,
           lower(translate(a.filename, 'İK', 'ik') COLLATE "C") AS filename
) lowered
CROSS JOIN LATERAL (
    SELECT EXISTS (SELECT 1 FROM calendar_events c WHERE c.cover_attachment_id = a.id) AS as_cover,
           EXISTS (
               SELECT 1 FROM scheduled_messages s
               WHERE s.sender_id = a.uploader_id AND a.id = ANY(s.attachment_ids)
                 AND s.sent_event_id IS NULL AND s.failed_reason = ''
           ) AS in_scheduled
) used
LEFT JOIN events e ON e.id = a.event_id
WHERE (sqlc.narg(room_id)::uuid IS NULL OR a.room_id = sqlc.narg(room_id)::uuid)
  AND (sqlc.narg(uploader_id)::uuid IS NULL OR a.uploader_id = sqlc.narg(uploader_id)::uuid)
  AND (@uploader_address::text = '' OR (a.uploader_id IS NULL AND a.uploader_address = @uploader_address::text))
  AND (NOT @stored::boolean OR a.origin_server IS NULL OR a.fetched_at IS NOT NULL)
  AND (sqlc.narg(file_id)::uuid IS NULL OR a.id = sqlc.narg(file_id)::uuid)
  AND (sqlc.narg(after_id)::uuid IS NULL
       OR (@by_size::boolean
           AND (a.size_bytes, a.id) < (@after_size::bigint, sqlc.narg(after_id)::uuid))
       OR (NOT @by_size::boolean
           AND (a.created_at, a.id) < (@after_time::timestamptz, sqlc.narg(after_id)::uuid)))
  AND (NOT @panel::boolean OR (
      e.id IS NOT NULL AND e.redacted_at IS NULL
      AND NOT EXISTS (
          SELECT 1 FROM message_lifetimes l
          WHERE l.event_id = a.event_id
            AND (l.kind IN ('once_seen', 'after_seeing') OR l.expires_at <= now())
      )
  ))
  AND NOT (@hide_blocked::boolean AND EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE b.blocker_id = @reader_id::uuid
        AND b.blocked_id IN (e.sender_id, (
            SELECT root.sender_id FROM events root
            WHERE root.id = e.thread_root_id AND root.type = 'message.sent'
        ))
  ))
  AND (@file_group::text = '' OR @file_group::text = CASE
      WHEN lowered.content_type LIKE ANY(@inert_image_types::text[]) THEN 'other'
      WHEN lowered.content_type LIKE ANY(@photo_types::text[]) THEN 'photos'
      WHEN lowered.content_type LIKE ANY(@video_types::text[]) THEN 'videos'
      WHEN lowered.content_type LIKE ANY(@audio_types::text[]) THEN 'audio'
      WHEN lowered.content_type LIKE ANY(@text_types::text[]) THEN 'documents'
      WHEN lowered.content_type LIKE ANY(@archive_types::text[])
        OR lowered.filename LIKE ANY(@archive_names::text[]) THEN 'other'
      WHEN lowered.content_type LIKE ANY(@document_types::text[])
        OR lowered.filename LIKE ANY(@document_names::text[]) THEN 'documents'
      ELSE 'other'
  END)
ORDER BY CASE WHEN @by_size::boolean THEN a.size_bytes END DESC,
         CASE WHEN NOT @by_size::boolean THEN a.created_at END DESC,
         a.id DESC
LIMIT @max_rows::integer;
