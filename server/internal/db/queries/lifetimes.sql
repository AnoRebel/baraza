-- name: SetMessageLifetime :one
-- Gives a message a lifetime, or replaces one it already has.
--
-- expires_at is supplied by the caller for 'after_sending', which knows it at
-- once, and left null for the seen-based kinds until reading decides it.
--
-- created_at stays when one is replaced: ResolveAfterSeeingLifetimes counts from
-- it, and a shorter time must not start again.
--
-- Once it is known when the message goes, that is the latest it can: no
-- replacement clears it or moves it later. A shorter time after seeing brings it
-- forward by the difference. Taken from the row as it is when this writes, since
-- the sweep may have decided it a moment ago.
INSERT INTO message_lifetimes (event_id, room_id, sender_id, kind, seconds, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (event_id) DO UPDATE
SET kind = EXCLUDED.kind,
    seconds = EXCLUDED.seconds,
    expires_at = CASE
        WHEN message_lifetimes.kind = 'after_seeing' AND EXCLUDED.kind = 'after_seeing'
        THEN message_lifetimes.expires_at
            - make_interval(secs => GREATEST(message_lifetimes.seconds - EXCLUDED.seconds, 0))
        -- The earlier of the two, or whichever is known.
        ELSE LEAST(message_lifetimes.expires_at, EXCLUDED.expires_at)
    END
RETURNING *;

-- name: GetMessageLifetime :one
SELECT * FROM message_lifetimes WHERE event_id = $1;

-- name: ListLifetimesForEvents :many
-- The lifetimes carried by a page of messages, so a timeline can disclose them
-- without a query per message.
SELECT * FROM message_lifetimes WHERE event_id = ANY(@event_ids::text[]);

-- name: RecordMessageViews :exec
-- Notes that messages have been on somebody's screen, as their application says.
--
-- First view only: the clock starts when they first read it, and a second
-- look does not restart it. A message that is not in the conversation, or not a
-- reply in the thread when one is given, is passed over, as is one deleted for
-- good meanwhile, rather than costing the others their view.
INSERT INTO message_views (event_id, viewer_id)
SELECT id, @viewer_id::uuid FROM events
WHERE id = ANY(@event_ids::text[])
  AND room_id = @room_id
  AND (sqlc.narg(thread_root_id)::text IS NULL OR thread_root_id = sqlc.narg(thread_root_id))
ORDER BY id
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

One that already has a time to go by, from the lifetime this one replaced, still
goes sooner if everybody has read it before then.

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
  AND (lifetime.expires_at IS NULL OR lifetime.expires_at > NOW())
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
is the latest first-view time plus the duration, counted from when the message
was first given a lifetime if everybody had seen it by then: a day-old look would
otherwise remove it at once. Nobody may still be owed a look:
a participant who has not seen it could still open it, and expiring before they
do would be the message vanishing unread. Asked person by person rather than by
counting views, since the sender's own view stands for nobody else's.

Somebody who has blocked the sender is owed none in a channel, and is in a
direct conversation; see ResolveOnceSeenLifetimes, moderators included.
*/
UPDATE message_lifetimes AS lifetime
SET expires_at = GREATEST(ready.last_seen, lifetime.created_at) + make_interval(secs => lifetime.seconds)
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
WHERE lifetime.event_id = ready.event_id
  -- Still so, if it was replaced or decided since it was read above.
  AND lifetime.kind = 'after_seeing' AND lifetime.expires_at IS NULL;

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
), held AS (
    -- As HoldMessagesOf has it, and before the first of them is emptied: an
    -- edit can have a lifetime of its own.
    SELECT m.id FROM events m
    WHERE m.type = 'message.sent' AND m.redacted_at IS NULL
      AND m.id = ANY(ARRAY(
          SELECT CASE e.type WHEN 'message.sent' THEN e.id
                 ELSE COALESCE(e.content->>'replaces', e.content->>'updates') END
          FROM events e JOIN due ON due.event_id = e.id
      ))
    ORDER BY m.room_id, m.sequence
    FOR NO KEY UPDATE
)
UPDATE events
SET content = '{}'::jsonb, redacted_at = NOW()
FROM due
WHERE events.id = due.event_id
  AND events.redacted_at IS NULL
  AND (SELECT count(*) FROM held) >= 0
RETURNING events.id, events.room_id;
