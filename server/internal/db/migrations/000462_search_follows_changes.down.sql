DROP TRIGGER IF EXISTS events_forget_emptied_change ON events;
DROP FUNCTION IF EXISTS forget_emptied_change();
DROP TRIGGER IF EXISTS events_recheck_changed_message ON events;
DROP FUNCTION IF EXISTS recheck_changed_message();
