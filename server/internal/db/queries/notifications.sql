-- The preference that applies to one conversation.
--
-- The room's own row when there is one, the person's global default
-- otherwise. Ordered so the specific row wins, which is what "override"
-- means: a channel setting beats the default rather than merging with it.
-- name: GetNotificationPreference :one
SELECT level, muted FROM notification_preferences
WHERE user_id = $1 AND (room_id = @room_id::uuid OR room_id IS NULL)
ORDER BY room_id NULLS LAST
LIMIT 1;

-- name: ListNotificationPreferences :many
SELECT room_id, level, muted FROM notification_preferences
WHERE user_id = $1;

-- name: SetGlobalNotificationPreference :exec
INSERT INTO notification_preferences (user_id, room_id, level, muted)
VALUES ($1, NULL, $2, $3)
ON CONFLICT (user_id) WHERE room_id IS NULL
DO UPDATE SET level = EXCLUDED.level, muted = EXCLUDED.muted, updated_at = now();

-- name: SetRoomNotificationPreference :exec
INSERT INTO notification_preferences (user_id, room_id, level, muted)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, room_id) WHERE room_id IS NOT NULL
DO UPDATE SET level = EXCLUDED.level, muted = EXCLUDED.muted, updated_at = now();

-- Raises a notification, once.
--
-- The conflict clause is what stops a redelivered or edited message notifying
-- somebody twice.
-- name: CreateNotification :execrows
-- One row, or none when they had been told already.
--
-- The conflict target matches the constraint: one per person, event, reason
-- and actor. Two people reacting to the same message are two things worth
-- hearing about; the same person reacting twice is one.
INSERT INTO notifications (id, user_id, room_id, event_id, reason, actor_address, detail)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, event_id, reason, actor_address) DO NOTHING;

-- name: ListUnreadNotifications :many
-- The actor comes from the notification rather than the event.
--
-- For a message the two are the same, but for a reaction the event is the
-- message that was reacted to — whose sender is usually the person being
-- notified. Taking the actor from the event would say you reacted to yourself.
SELECT n.id, n.room_id, n.event_id, n.reason, n.created_at,
       n.actor_address, n.detail,
       e.sender_address, e.content
FROM notifications n
JOIN events e ON e.id = n.event_id
WHERE n.user_id = $1 AND n.read_at IS NULL
ORDER BY n.created_at DESC
LIMIT $2;

-- name: CountUnreadNotifications :one
SELECT count(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL;

-- name: MarkNotificationRead :exec
UPDATE notifications SET read_at = now()
WHERE id = $1 AND user_id = $2 AND read_at IS NULL;

-- Withdraws notifications for messages read elsewhere.
--
-- Reading a conversation on a phone must clear what a laptop is showing, which
-- is why this is keyed on the room rather than on individual notifications.
-- name: MarkRoomNotificationsRead :exec
UPDATE notifications SET read_at = now()
WHERE user_id = $1 AND room_id = $2 AND read_at IS NULL;

-- name: ListUnreadNotificationsGrouped :many
-- One entry per conversation, standing for everything unread in it.
--
-- Ten messages in a busy channel is one thing worth knowing about, not ten:
-- a list showing each separately buries every other conversation under the
-- noisiest one, which is the failure that makes people stop reading the list.
--
-- Grouped at read time rather than by writing fewer rows, because each
-- notification must stay individually dismissible — reading one message should
-- withdraw its own notification, not the group's.
--
-- DISTINCT ON takes the newest per room, and the counts describe what it
-- stands for: how many, and how many people are involved.
SELECT DISTINCT ON (n.room_id)
       n.id, n.room_id, n.event_id, n.reason, n.created_at,
       n.actor_address, n.detail,
       e.sender_address, e.content,
       (SELECT count(*) FROM notifications g
         WHERE g.user_id = n.user_id AND g.room_id = n.room_id AND g.read_at IS NULL
       )::bigint AS group_count,
       (SELECT count(DISTINCT g.actor_address) FROM notifications g
         WHERE g.user_id = n.user_id AND g.room_id = n.room_id AND g.read_at IS NULL
       )::bigint AS actor_count
FROM notifications n
JOIN events e ON e.id = n.event_id
WHERE n.user_id = $1 AND n.read_at IS NULL
ORDER BY n.room_id, n.created_at DESC;

-- name: MarkRoomNotificationsReadForUser :exec
-- Dismisses everything unread in one conversation.
--
-- What a grouped entry needs: dismissing the summary must dismiss what it
-- stood for, or the group reappears the moment the list is redrawn.
UPDATE notifications SET read_at = now()
WHERE user_id = $1 AND room_id = $2 AND read_at IS NULL;

-- name: MarkNotificationsReadUpTo :exec
-- Dismisses what one message of a conversation, or of one thread in it, leaves
-- nothing more to say about: the messages up to it, and whatever else had
-- happened by the time it was sent. A reaction to an earlier message may be
-- newer than this one, and then it is still news.
UPDATE notifications n SET read_at = now()
FROM events e, events upto
WHERE e.id = n.event_id AND upto.id = @event_id AND e.room_id = upto.room_id
  AND n.user_id = @user_id AND n.room_id = upto.room_id AND n.read_at IS NULL
  AND e.thread_root_id IS NOT DISTINCT FROM upto.thread_root_id
  AND e.sequence <= upto.sequence
  AND (n.reason IN ('mention', 'direct', 'thread', 'reply')
       OR n.created_at <= to_timestamp(upto.created_at / 1000.0));

-- name: WithdrawNotificationsFrom :exec
-- Dismisses what somebody has not read yet about one person's messages in
-- channels, which they have just blocked: each one quotes the message.
UPDATE notifications n SET read_at = now()
FROM events e, rooms r
WHERE e.id = n.event_id AND r.id = n.room_id
  AND n.user_id = @user_id AND n.read_at IS NULL
  AND e.sender_id = @sender_id AND e.type = 'message.sent' AND r.kind <> 'direct';

-- name: ListNotifiedAbout :many
-- Who holds a notification about a message, read or not: what their desktop
-- shows of it may still be there after they have read it somewhere else.
SELECT DISTINCT user_id FROM notifications WHERE event_id = $1;

-- name: ListMissedMessages :many
-- The last few messages somebody was notified of since a moment and has not
-- read, in each conversation, with how many there were there. The conversation
-- with the newest comes first, and its newest message. Uses
-- notifications_unread_idx.
WITH missed AS (
    -- Once for a message, whatever it was raised for.
    SELECT DISTINCT ON (n.event_id)
           n.event_id, n.room_id, n.reason, n.created_at, e.sequence
    FROM notifications n
    JOIN events e ON e.id = n.event_id
    WHERE n.user_id = @user_id AND n.read_at IS NULL
      AND n.created_at >= @since::timestamptz
      AND n.reason IN ('mention', 'direct', 'thread', 'reply')
      AND e.redacted_at IS NULL
    ORDER BY n.event_id, n.created_at
), placed AS (
    SELECT event_id, room_id, reason,
           row_number() OVER (PARTITION BY room_id ORDER BY sequence DESC) AS place,
           count(*) OVER (PARTITION BY room_id) AS in_room,
           max(created_at) OVER (PARTITION BY room_id) AS latest
    FROM missed
)
SELECT event_id, room_id, reason, in_room::bigint AS in_room
FROM placed
WHERE place <= @each::bigint
ORDER BY latest DESC, room_id, place;

-- name: MessageAsItStands :one
-- What a message says now: its own content, or that of the last edit or update
-- of it, and the place in the conversation of whichever it is. Nothing for one
-- that is gone. Uses events_refers_to_idx.
SELECT COALESCE(change.content, said.content)::jsonb AS content,
       COALESCE(change.sequence, said.sequence)::bigint AS sequence
FROM events said
LEFT JOIN LATERAL (
    SELECT e.content, e.sequence FROM events e
    WHERE COALESCE(e.content->>'replaces', e.content->>'updates', e.content->>'redacts') = said.id
      AND e.room_id = said.room_id
      AND e.type IN ('message.edited', 'message.updated')
      AND e.redacted_at IS NULL
    ORDER BY e.sequence DESC
    LIMIT 1
) change ON TRUE
WHERE said.id = $1 AND said.redacted_at IS NULL;

-- name: SavePushSubscription :one
-- Records where a device can be reached.
--
-- A browser resubscribing returns the same endpoint, so this updates rather
-- than inserting a second row — two rows for one device would deliver every
-- notification twice. The failure count resets, since a resubscription is the
-- browser saying this endpoint works. Whoever registers it now is who it is
-- for, and it ends with what they registered it with.
INSERT INTO push_subscriptions (id, user_id, endpoint, p256dh_key, auth_key, user_agent, session_id, token_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (endpoint) DO UPDATE
SET user_id     = EXCLUDED.user_id,
    p256dh_key  = EXCLUDED.p256dh_key,
    auth_key    = EXCLUDED.auth_key,
    user_agent  = EXCLUDED.user_agent,
    session_id  = EXCLUDED.session_id,
    token_id    = EXCLUDED.token_id,
    made_before = NULL,
    failures    = 0
RETURNING *;

-- name: HasPushSubscription :one
-- Whether this device is registered for this person.
SELECT EXISTS (SELECT 1 FROM push_subscriptions WHERE endpoint = $1 AND user_id = $2);

-- name: ListPushSubscriptions :many
-- Only those whose session or token is not over, which is asked each time so
-- that one that ran out a moment ago is not sent to.
SELECT push_subscriptions.* FROM push_subscriptions
JOIN live_push_subscriptions live ON live.id = push_subscriptions.id
WHERE push_subscriptions.user_id = $1
ORDER BY push_subscriptions.created_at;

-- name: DeleteEndedPushSubscriptions :exec
-- Removes a person's registrations whose session or token is over.
DELETE FROM push_subscriptions push
WHERE push.user_id = $1
  AND NOT EXISTS (SELECT 1 FROM live_push_subscriptions live WHERE live.id = push.id);

-- name: DeletePushSubscription :execrows
-- Scoped to the owner, so one person cannot unsubscribe another's device.
DELETE FROM push_subscriptions WHERE id = $1 AND user_id = $2;

-- name: DeletePushSubscriptionByEndpoint :exec
-- Used when the push service reports a subscription gone, where the endpoint
-- is all the caller has.
DELETE FROM push_subscriptions WHERE endpoint = $1;

-- name: RecordPushSuccess :exec
UPDATE push_subscriptions
SET last_used_at = NOW(), failures = 0
WHERE endpoint = $1;

-- name: RecordPushFailure :exec
UPDATE push_subscriptions SET failures = failures + 1 WHERE endpoint = $1;

-- name: PrunePushSubscriptions :execrows
-- Removes subscriptions that have failed repeatedly without the service ever
-- saying they are gone, and those whose session or token has run out.
--
-- Some services fail for a while and recover, so one failure is not enough;
-- a long run of them means nothing is listening, and continuing to try costs
-- a request per notification forever.
DELETE FROM push_subscriptions push
WHERE push.failures >= $1
  OR NOT EXISTS (SELECT 1 FROM live_push_subscriptions live WHERE live.id = push.id);

-- name: SetHidePushContent :exec
UPDATE users SET hide_push_content = $2 WHERE id = $1;
