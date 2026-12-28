/*
Who is out of a room because somebody else took them out.

Being gone from room_members does not say how somebody went, and what they made
for others to come in by stops only if it was not their own choice. A row is
written with the removal and goes when they are a member again, so it says how
they went last. Nothing is known of those who went before this: they count as
having left.
*/
CREATE TABLE room_removals (
    room_id    UUID        NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    user_id    UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    removed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (room_id, user_id)
);

-- For taking an account's rows with it.
CREATE INDEX room_removals_user_idx ON room_removals (user_id);
