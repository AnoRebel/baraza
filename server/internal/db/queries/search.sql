-- name: HoldMessageForSearch :execrows
-- Holds a message until this transaction ends, and says whether there is one:
-- not once it was deleted. Whoever else indexes, changes or deletes it waits.
SELECT id FROM events
WHERE id = $1 AND type = 'message.sent' AND redacted_at IS NULL
FOR NO KEY UPDATE;

-- name: IndexMessage :exec
-- Holds the words of a message, which are those of the event at @sequence: the
-- message or a change of it. Never over the words of a later change, and never
-- for a message that was deleted.
INSERT INTO message_search (event_id, room_id, sender_id, sender_address, body, sent_at, sequence)
SELECT id, room_id, sender_id, sender_address, @body, created_at, @sequence::bigint
FROM events WHERE id = @event_id AND redacted_at IS NULL
FOR SHARE
ON CONFLICT (event_id) DO UPDATE
SET body = EXCLUDED.body, sequence = EXCLUDED.sequence
WHERE message_search.sequence IS NULL OR message_search.sequence <= EXCLUDED.sequence;

-- name: LockSearchCatchUp :one
-- Taken by the one node that corrects what search holds, for as long as its
-- connection lasts.
SELECT pg_try_advisory_lock(hashtextextended('search:catch-up', 0));

-- name: ListUncheckedForSearch :many
-- Messages whose words may not be what their conversation shows, newest first,
-- after the last one of the batch before. Uses message_search_unchecked_idx.
SELECT event_id, sent_at FROM message_search
WHERE sequence IS NULL AND (sent_at, event_id) < (@sent_at::bigint, @event_id::text)
ORDER BY sent_at DESC, event_id DESC
LIMIT @batch;

-- name: UnindexMessage :exec
DELETE FROM message_search WHERE event_id = $1;

-- Full-text search, restricted to rooms the caller is in.
--
-- The membership join is the authorisation, done in the query rather than by
-- filtering afterwards: a result that is fetched and then discarded has still
-- been read from disk, and a mistake in the filtering would leak it.
--
-- websearch_to_tsquery never raises a syntax error, whatever is typed at it,
-- which is why hostile input needs no sanitising here.
--
-- Messages of people the searcher has blocked are left out here for the same
-- reason, and so that they do not use up the limit: everywhere but in direct
-- conversations and where the searcher moderates. moderates is the answer for
-- most channels, and moderates_except the channels it is the other way round in.
-- name: SearchMessages :many
SELECT s.event_id, s.room_id, s.sender_address, s.body, s.sent_at,
       ts_headline('english', s.body, websearch_to_tsquery('english', @query::text),
                   'StartSel=<mark>, StopSel=</mark>, MaxFragments=2, MaxWords=18, MinWords=5')
           AS highlighted
FROM message_search s
JOIN room_members m ON m.room_id = s.room_id AND m.user_id = @user_id
WHERE s.search_vector @@ websearch_to_tsquery('english', @query::text)
  -- Emptied, to be read again. A search for what is not there would match it.
  AND s.body <> ''
  AND (@all_rooms::boolean OR s.room_id = @room_id::uuid)
  AND NOT EXISTS (
      SELECT 1 FROM user_blocks b JOIN rooms r ON r.id = s.room_id
      WHERE b.blocker_id = @user_id AND b.blocked_id = s.sender_id
        AND r.kind <> 'direct'
        AND COALESCE(r.id = ANY(@moderates_except::uuid[]), false) = @moderates::boolean
  )
ORDER BY s.sent_at DESC
LIMIT @result_limit;

-- Prefix and fuzzy matching, for search-as-you-type.
--
-- websearch_to_tsquery cannot match a prefix, so "mkut" finds nothing there.
-- Trigram similarity finds it, and tolerates a typo at the same time.
-- name: SearchMessagesFuzzy :many
SELECT s.event_id, s.room_id, s.sender_address, s.body, s.sent_at,
       similarity(s.body, @query::text) AS score
FROM message_search s
JOIN room_members m ON m.room_id = s.room_id AND m.user_id = @user_id
WHERE (
        s.body ILIKE '%' || @query::text || '%'
        OR similarity(s.body, @query::text) > 0.2
      )
  AND s.body <> ''
  AND (@all_rooms::boolean OR s.room_id = @room_id::uuid)
  AND NOT EXISTS (
      SELECT 1 FROM user_blocks b JOIN rooms r ON r.id = s.room_id
      WHERE b.blocker_id = @user_id AND b.blocked_id = s.sender_id
        AND r.kind <> 'direct'
        AND COALESCE(r.id = ANY(@moderates_except::uuid[]), false) = @moderates::boolean
  )
ORDER BY s.sent_at DESC
LIMIT @result_limit;

-- Rooms a person may find, by name or topic.
--
-- No index is added for this, deliberately. A server has hundreds of channels
-- where it has millions of messages, so Postgres reads the table and is done
-- before an index lookup would have finished planning — and an index here
-- would cost storage and a write on every rename for nothing.
--
-- Visibility is the authorisation: a private channel appears only to somebody
-- already in it, so searching cannot be used to discover that one exists.
-- name: SearchRooms :many
SELECT r.id, r.slug, r.name, r.topic, r.kind, r.visibility,
       (r.archived_at IS NOT NULL) AS archived,
       (m.user_id IS NOT NULL) AS is_member
FROM rooms r
LEFT JOIN room_members m ON m.room_id = r.id AND m.user_id = @user_id
WHERE r.kind NOT IN ('direct', 'project', 'issue-discussion', 'event')
  AND (r.visibility = 'public' OR m.user_id IS NOT NULL)
  AND (
        r.name ILIKE '%' || @query::text || '%'
        OR r.slug ILIKE '%' || @query::text || '%'
        OR coalesce(r.topic, '') ILIKE '%' || @query::text || '%'
      )
ORDER BY (m.user_id IS NOT NULL) DESC, r.name
LIMIT @result_limit;

-- People, by username or display name.
--
-- Only what a member list already discloses: a name and an address. Anything
-- somebody has chosen to withhold stays withheld, and search must not become
-- the way around a privacy setting.
-- name: SearchPeople :many
SELECT id, username, display_name
FROM users
WHERE (username ILIKE '%' || @query::text || '%'
   OR display_name ILIKE '%' || @query::text || '%')
  -- Guests of a call are nobody to find.
  AND guest_call IS NULL
ORDER BY
  -- An exact match first, then a prefix, then anything containing it. Somebody
  -- typing a whole username wants that person, not the twelve others whose
  -- names contain it.
  (lower(username) = lower(@query::text)) DESC,
  (username ILIKE @query::text || '%') DESC,
  username
LIMIT @result_limit;
