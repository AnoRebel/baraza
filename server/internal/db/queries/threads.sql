-- name: ListThreadReplies :many
-- Without the messages of people the reader has blocked, when asked to hide
-- them, and without the edits of those messages, as in ListRoomEvents.
SELECT * FROM events
WHERE events.thread_root_id = @thread_root_id
  AND NOT EXISTS (
      SELECT 1
      FROM events said
      JOIN user_blocks b ON b.blocked_id = said.sender_id
      WHERE @hide_blocked::boolean AND b.blocker_id = @reader_id
        AND said.id = CASE events.type
            WHEN 'message.sent' THEN events.id
            WHEN 'message.edited' THEN events.content->>'replaces'
            WHEN 'message.updated' THEN events.content->>'updates'
        END
  )
  -- One whose content is gone no longer says whose message it changed. It holds
  -- nothing to read either, so it is left out with the rest.
  AND NOT (@hide_blocked::boolean AND events.redacted_at IS NOT NULL
           AND events.type IN ('message.edited', 'message.updated'))
ORDER BY events.sequence;

-- name: CountThreadReplies :one
-- The replies there are to read: one deleted is not counted, nor one whose time
-- has come, whether or not ExpireMessagesByLifetime has been round to it.
SELECT COUNT(*) FROM events
WHERE thread_root_id = $1 AND type = 'message.sent' AND redacted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM message_lifetimes l WHERE l.event_id = events.id AND l.expires_at <= now());

-- name: ListThreadSummaries :many
-- How many replies each of a set of messages has, counted as in
-- CountThreadReplies, and when the latest arrived, so a timeline can show
-- "3 replies" without fetching them.
SELECT thread_root_id, COUNT(*)::bigint AS reply_count, MAX(created_at)::bigint AS last_reply_at
FROM events
WHERE thread_root_id = ANY($1::text[]) AND type = 'message.sent' AND redacted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM message_lifetimes l WHERE l.event_id = events.id AND l.expires_at <= now())
GROUP BY thread_root_id;

-- name: ListRepliesToDelete :many
-- The replies that still hold something, oldest first. One whose time has come
-- is among them until its content has gone.
SELECT id FROM events
WHERE thread_root_id = $1 AND type = 'message.sent' AND redacted_at IS NULL
ORDER BY sequence;

-- name: ListRoomTimelineExcludingReplies :many
-- The main timeline: replies live in their thread, not in the channel, unless
-- explicitly surfaced. Messages of people the reader has blocked, and edits of
-- them, are left out when asked, as in ListRoomEvents and before the limit, so
-- they do not use it up.
SELECT * FROM events
WHERE events.room_id = @room_id AND events.thread_root_id IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM events said
      JOIN user_blocks b ON b.blocked_id = said.sender_id
      WHERE @hide_blocked::boolean AND b.blocker_id = @reader_id
        AND said.id = CASE events.type
            WHEN 'message.sent' THEN events.id
            WHEN 'message.edited' THEN events.content->>'replaces'
            WHEN 'message.updated' THEN events.content->>'updates'
        END
  )
  -- One whose content is gone no longer says whose message it changed. It holds
  -- nothing to read either, so it is left out with the rest.
  AND NOT (@hide_blocked::boolean AND events.redacted_at IS NOT NULL
           AND events.type IN ('message.edited', 'message.updated'))
ORDER BY events.sequence DESC
LIMIT @max_rows;

-- name: FindDirectRoom :one
SELECT * FROM rooms WHERE participant_key = $1;

-- name: CreateDirectRoom :one
INSERT INTO rooms (id, name, kind, visibility, home_server, created_by, participant_key)
VALUES ($1, $2, 'direct', 'private', $3, $4, $5)
RETURNING *;

-- name: ListDirectRoomsForUser :many
SELECT rooms.*
FROM rooms
JOIN room_members ON room_members.room_id = rooms.id
WHERE room_members.user_id = $1 AND rooms.kind = 'direct'
ORDER BY rooms.updated_at DESC;

-- name: CountUnread :one
-- Messages after the member's read position, excluding their own: a person's
-- own messages are not unread to them.
SELECT COUNT(*)
FROM events
JOIN room_members ON room_members.room_id = events.room_id
WHERE events.room_id = $1
  AND room_members.user_id = $2
  AND events.sequence > COALESCE(room_members.read_sequence, 0)
  AND events.type = 'message.sent'
  -- Replies have their own read position, per thread.
  AND events.thread_root_id IS NULL
  AND (events.sender_id IS NULL OR events.sender_id <> $2);

-- name: ListUnreadCounts :many
-- Unread counts for every room a person is in, in one query rather than one
-- per room.
--
-- Messages of people the reader has blocked are not counted, except in direct
-- conversations and where the reader moderates. That differs by channel, so it
-- arrives as one answer for most channels and the channels it is the other way
-- round in.
SELECT room_members.room_id,
       COUNT(events.id)::bigint AS unread
FROM room_members
JOIN rooms ON rooms.id = room_members.room_id
LEFT JOIN events ON events.room_id = room_members.room_id
    AND events.sequence > COALESCE(room_members.read_sequence, 0)
    AND events.type = 'message.sent'
    AND events.thread_root_id IS NULL
    AND (events.sender_id IS NULL OR events.sender_id <> room_members.user_id)
    AND NOT EXISTS (
        SELECT 1 FROM user_blocks b
        WHERE b.blocker_id = room_members.user_id AND b.blocked_id = events.sender_id
          AND rooms.kind <> 'direct'
          AND COALESCE(rooms.id = ANY(@moderates_except::uuid[]), false) = @moderates::boolean
    )
WHERE room_members.user_id = @user_id
GROUP BY room_members.room_id;

-- name: ListRoomThreadSummaries :many
-- Reply counts for every thread in a room, in one query.
--
-- By room rather than by a list of message identifiers: a timeline wants the
-- counts for what it is drawing, and asking per message meant one request per
-- message. Replies are counted against the room they were sent to, so a root
-- that has scrolled out of the loaded window still reports correctly.
--
-- Unread is counted only in threads the reader follows: every thread in a busy
-- channel showing a badge would be a badge nobody reads.
--
-- Replies by people the reader has blocked are not counted when they are
-- hidden, or the count would promise replies the thread does not show. Nor are
-- deleted and expired ones, as in CountThreadReplies.
SELECT e.thread_root_id,
       COUNT(*)::bigint AS reply_count,
       MAX(e.created_at)::bigint AS last_reply_at,
       COUNT(*) FILTER (
           WHERE COALESCE(r.following, false)
             AND e.sequence > COALESCE(r.read_sequence, 0)
             AND (e.sender_id IS NULL OR e.sender_id <> @user_id::uuid)
       )::bigint AS unread
FROM events e
LEFT JOIN thread_reads r ON r.root_event_id = e.thread_root_id AND r.user_id = @user_id::uuid
WHERE e.room_id = @room_id::uuid AND e.thread_root_id IS NOT NULL AND e.type = 'message.sent'
  AND e.redacted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM message_lifetimes l WHERE l.event_id = e.id AND l.expires_at <= now())
  AND NOT EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE @hide_blocked::boolean AND b.blocker_id = @user_id::uuid AND b.blocked_id = e.sender_id
  )
GROUP BY e.thread_root_id;

-- name: GetThreadRead :one
SELECT * FROM thread_reads WHERE user_id = $1 AND root_event_id = $2;

-- name: MarkThreadRead :exec
-- Never backwards: a view that is behind cannot resurface replies already read.
--
-- Records what it passed in the thread as seen, as SetReadPosition does in the
-- channel.
WITH moved AS (
    INSERT INTO thread_reads (user_id, root_event_id, read_sequence)
    VALUES (@user_id, @root_event_id, @read_sequence)
    ON CONFLICT (user_id, root_event_id)
    DO UPDATE SET read_sequence = EXCLUDED.read_sequence
    WHERE thread_reads.read_sequence < EXCLUDED.read_sequence
    RETURNING user_id, root_event_id, read_sequence
)
INSERT INTO message_views (event_id, viewer_id)
SELECT event.id, moved.user_id
FROM moved
LEFT JOIN thread_reads before ON before.user_id = moved.user_id AND before.root_event_id = moved.root_event_id
JOIN rooms room ON room.id = @room_id
JOIN message_lifetimes lifetime ON lifetime.room_id = @room_id
JOIN events event ON event.id = lifetime.event_id
WHERE lifetime.kind = 'after_seeing' AND lifetime.expires_at IS NULL
  AND event.thread_root_id = moved.root_event_id
  AND event.sequence > COALESCE(before.read_sequence, 0) AND event.sequence <= moved.read_sequence
  AND event.sender_id IS DISTINCT FROM moved.user_id
  AND NOT EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE b.blocker_id = moved.user_id AND b.blocked_id = event.sender_id
        AND room.kind <> 'direct'
  )
ORDER BY event.id
ON CONFLICT (event_id, viewer_id) DO NOTHING;

-- name: ChooseThreadFollowing :exec
-- Somebody deciding for themselves, which participation never overrides.
INSERT INTO thread_reads (user_id, root_event_id, following, chosen)
VALUES ($1, $2, $3, true)
ON CONFLICT (user_id, root_event_id)
DO UPDATE SET following = EXCLUDED.following, chosen = true;

-- name: FollowThreadByTakingPart :exec
-- Following because of taking part, unless the person has already decided.
INSERT INTO thread_reads (user_id, root_event_id, following)
VALUES ($1, $2, true)
ON CONFLICT (user_id, root_event_id)
DO UPDATE SET following = true WHERE NOT thread_reads.chosen;

-- name: ListThreadFollowers :many
SELECT user_id FROM thread_reads WHERE root_event_id = $1 AND following;

-- name: ListRoomMessagesUpTo :many
-- The channel's messages at or before a position, newest first, for reading
-- back from it. Edits, updates and deletions are not messages: they are
-- fetched alongside, by what they refer to, so a page is not spent on them.
-- Replies stay in their thread.
--
-- Messages of people the reader has blocked are left out when asked, before
-- the limit, so a page is as full as it would be without them.
SELECT * FROM events
WHERE room_id = @room_id AND thread_root_id IS NULL
  AND type NOT IN ('message.edited', 'message.updated', 'message.deleted')
  AND sequence <= @up_to
  AND (type <> 'message.sent' OR NOT EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE @hide_blocked::boolean AND b.blocker_id = @reader_id AND b.blocked_id = events.sender_id
  ))
ORDER BY sequence DESC
LIMIT @max_rows;

-- name: ListRoomMessagesAfter :many
-- The channel's messages after a position, oldest first, for reading forward.
-- Blocked people's messages are left out as in ListRoomMessagesUpTo.
SELECT * FROM events
WHERE room_id = @room_id AND thread_root_id IS NULL
  AND type NOT IN ('message.edited', 'message.updated', 'message.deleted')
  AND sequence > @after
  AND (type <> 'message.sent' OR NOT EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE @hide_blocked::boolean AND b.blocker_id = @reader_id AND b.blocked_id = events.sender_id
  ))
ORDER BY sequence
LIMIT @max_rows;

-- name: ListChangesToMessages :many
-- The edits, updates and deletions that apply to a set of messages, in the
-- order they happened. Matches the expression of events_refers_to_idx.
SELECT * FROM events
WHERE room_id = @room_id
  AND type IN ('message.edited', 'message.updated', 'message.deleted')
  AND COALESCE(content->>'replaces', content->>'updates', content->>'redacts') = ANY(@message_ids::text[])
ORDER BY sequence;
