/*
Files deleted from messages that stayed.

How many of each type a message lost, and nothing about them: not a name, a
digest or who sent them, since what was removed is not to be kept in another
form. It is what lets the message say "Photo removed", and what keeps a file
from another server from coming back when its message is delivered again.

Kept only as long as the message is. One that is deleted, expires or is erased
keeps its row and loses its content, by several statements, so a trigger
follows them all.
*/
CREATE TABLE removed_files (
    event_id   TEXT    NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    file_group TEXT    NOT NULL CHECK (file_group IN ('photos', 'videos', 'audio', 'documents', 'other')),
    files      INTEGER NOT NULL DEFAULT 1 CHECK (files > 0),
    PRIMARY KEY (event_id, file_group)
);

CREATE FUNCTION forget_removed_files() RETURNS trigger AS $$
BEGIN
    DELETE FROM removed_files WHERE event_id = NEW.id;
    RETURN NULL;
END
$$ LANGUAGE plpgsql;

CREATE TRIGGER events_forget_removed_files AFTER UPDATE OF redacted_at ON events
    FOR EACH ROW WHEN (OLD.redacted_at IS NULL AND NEW.redacted_at IS NOT NULL)
    EXECUTE FUNCTION forget_removed_files();
