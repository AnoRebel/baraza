-- What was emptied stays empty.
DROP TRIGGER IF EXISTS events_empty_late_message_change ON events;
DROP FUNCTION IF EXISTS empty_late_message_change();
DROP TRIGGER IF EXISTS events_empty_message_changes ON events;
DROP FUNCTION IF EXISTS empty_message_changes();
