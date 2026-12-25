DROP TRIGGER IF EXISTS attachments_queue_bytes ON attachments;
DROP FUNCTION IF EXISTS queue_attachment_bytes();
-- The version before removes whatever is queued without asking what uses it.
DELETE FROM storage_deletions
WHERE key IN (SELECT storage_key FROM attachments UNION SELECT preview_key FROM attachments WHERE preview_key IS NOT NULL);
