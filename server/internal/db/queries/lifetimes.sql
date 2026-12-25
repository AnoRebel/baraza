-- name: SetMessageLifetime :one
-- Gives a message a lifetime, or replaces one it already has.
--
-- expires_at is supplied by the caller for 'after_sending', which knows it at
-- once, and left null for the seen-based kinds until reading decides it.
INSERT INTO message_lifetimes (event_id, room_id, sender_id, kind, seconds, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (event_id) DO UPDATE
SET kind = EXCLUDED.kind,
    seconds = EXCLUDED.seconds,
    expires_at = EXCLUDED.expires_at
RETURNING *;

-- name: GetMessageLifetime :one
SELECT * FROM message_lifetimes WHERE event_id = $1;

-- name: ListLifetimesForEvents :many
-- The lifetimes carried by a page of messages, so a timeline can disclose them
-- without a query per message.
SELECT * FROM message_lifetimes WHERE event_id = ANY(@event_ids::text[]);

-- name: RecordMessageViews :exec
-- Notes that somebody has seen a page of messages.
--
-- First view only: the clock starts when they first read it, and a second
-- look does not restart it. A message deleted for good meanwhile is passed over
-- rather than costing the others their view.
INSERT INTO message_views (event_id, viewer_id)
SELECT id, @viewer_id::uuid FROM events
WHERE id = ANY(@event_ids::text[])
ORDER BY id
ON CONFLICT (event_id, viewer_id) DO NOTHING;

-- name: RecordViewsByReadMarks :exec
/*
Notes that everybody whose read mark is already past a message has seen it, for
one just given a time that starts when each person reads it. Theirs starts now:
nothing says when they did. A reply is read by its thread's mark.

Somebody who has blocked the sender is left out in a channel, as in
ResolveOnceSeenLifetimes: their mark goes past what they are not shown.

The marks are locked first, which waits for any being moved at this moment, and
reads them as they then are. Whoever moves theirs later finds the lifetime. It
must already be stored for others to see, so this is not for the transaction
that stores it.
*/
WITH message AS (
    SELECT event.id, event.room_id, event.sender_id, event.sequence, event.thread_root_id, room.kind
    FROM events event JOIN rooms room ON room.id = event.room_id
    WHERE event.id = @event_id
),
in_channel AS MATERIALIZED (
    SELECT member.user_id, member.read_sequence
    FROM message JOIN room_members member ON member.room_id = message.room_id
    WHERE message.thread_root_id IS NULL
    FOR SHARE OF member
),
in_thread AS MATERIALIZED (
    SELECT mark.user_id, mark.read_sequence
    FROM message
    JOIN room_members member ON member.room_id = message.room_id
    JOIN thread_reads mark ON mark.user_id = member.user_id AND mark.root_event_id = message.thread_root_id
    FOR SHARE OF mark
)
INSERT INTO message_views (event_id, viewer_id)
SELECT message.id, mark.user_id
FROM message, (SELECT * FROM in_channel UNION ALL SELECT * FROM in_thread) AS mark
WHERE mark.read_sequence >= message.sequence
  AND mark.user_id IS DISTINCT FROM message.sender_id
  AND NOT EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE b.blocker_id = mark.user_id AND b.blocked_id = message.sender_id
        AND message.kind <> 'direct'
  )
ON CONFLICT (event_id, viewer_id) DO NOTHING;

-- name: ResolveOnceSeenLifetimes :exec
/*
Sets an expiry on messages that expire once every other participant has seen
them.

"Every other participant" excludes the sender, who has necessarily seen what
they wrote — waiting for them would mean a message that never expires in a
conversation they have left open.

Seen is read from the room's own read marks, which are a high-water sequence
per member: somebody whose mark has passed this message's sequence has read it.
That is what the room already tracks, and a second per-message record would be
a second thing to keep in step.

A room with no other participants resolves immediately, which is correct: there
is nobody left to wait for.

Somebody who has blocked the sender is not waited for in a channel, where the
message is hidden from them: their read mark goes only as far as the last
message they were shown, which may be before it. In a direct conversation a
block hides nothing, so there they are. A moderator is shown the message despite
the block, and is not waited for either: who moderates is not something this
query can tell, and waiting for ever is the worse mistake.
*/
UPDATE message_lifetimes AS lifetime
SET expires_at = NOW()
FROM events AS event
JOIN rooms AS room ON room.id = event.room_id
WHERE lifetime.event_id = event.id
  AND lifetime.kind = 'once_seen'
  AND lifetime.expires_at IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM room_members member
      WHERE member.room_id = lifetime.room_id
        AND member.user_id IS DISTINCT FROM event.sender_id
        AND COALESCE(member.read_sequence, 0) < event.sequence
        AND NOT EXISTS (
            SELECT 1 FROM user_blocks b
            WHERE b.blocker_id = member.user_id AND b.blocked_id = event.sender_id
              AND room.kind <> 'direct'
        )
  );

-- name: ResolveAfterSeeingLifetimes :exec
/*
Sets an expiry on messages that expire a while after each recipient first sees
them.

The message goes when the last recipient's own clock has run out, so the expiry
is the latest first-view time plus the duration. Nobody may still be owed a look:
a participant who has not seen it could still open it, and expiring before they
do would be the message vanishing unread. Asked person by person rather than by
counting views, since the sender's own view stands for nobody else's.

Somebody who has blocked the sender is owed none in a channel, and is in a
direct conversation; see ResolveOnceSeenLifetimes, moderators included.
*/
UPDATE message_lifetimes AS lifetime
SET expires_at = ready.last_seen + make_interval(secs => lifetime.seconds)
FROM (
    /*
        Which messages nobody is still owed a look at, and when the last of them
        first saw it.

        Gathered in its own subquery rather than a LATERAL beside the UPDATE:
        a lateral cannot reference the table being updated, which Postgres
        reports as an invalid FROM-clause reference rather than anything about
        laterals.
    */
    SELECT
        lifetime.event_id,
        MAX(view.seen_at) AS last_seen
    FROM message_lifetimes lifetime
    JOIN events event ON event.id = lifetime.event_id
    JOIN rooms room ON room.id = lifetime.room_id
    JOIN message_views view ON view.event_id = lifetime.event_id
    WHERE lifetime.kind = 'after_seeing'
      AND lifetime.expires_at IS NULL
      AND NOT EXISTS (
          SELECT 1
          FROM room_members member
          WHERE member.room_id = lifetime.room_id
            AND member.user_id IS DISTINCT FROM event.sender_id
            AND NOT EXISTS (
                SELECT 1 FROM message_views seen
                WHERE seen.event_id = lifetime.event_id AND seen.viewer_id = member.user_id
            )
            AND NOT EXISTS (
                SELECT 1 FROM user_blocks b
                WHERE b.blocker_id = member.user_id AND b.blocked_id = event.sender_id
                  AND room.kind <> 'direct'
            )
      )
    GROUP BY lifetime.event_id
) AS ready
WHERE lifetime.event_id = ready.event_id;

-- name: ExpireMessagesByLifetime :many
-- Redacts messages whose lifetime has run out.
--
-- Redacts rather than deletes, as retention does: the event stays so the
-- sequence has no holes and the placeholder shows something was there.
WITH due AS (
    SELECT lifetime.event_id
    FROM message_lifetimes lifetime
    JOIN events ON events.id = lifetime.event_id
    WHERE lifetime.expires_at IS NOT NULL
      AND lifetime.expires_at <= NOW()
      AND events.redacted_at IS NULL
    ORDER BY lifetime.expires_at
    LIMIT @batch_size::int
)
UPDATE events
SET content = '{}'::jsonb, redacted_at = NOW()
FROM due
WHERE events.id = due.event_id
RETURNING events.id, events.room_id;
