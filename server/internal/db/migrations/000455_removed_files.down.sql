DROP TRIGGER IF EXISTS events_forget_removed_files ON events;
DROP FUNCTION IF EXISTS forget_removed_files();
DROP TABLE IF EXISTS removed_files;
