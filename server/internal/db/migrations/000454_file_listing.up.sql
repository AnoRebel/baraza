-- Listing the files of a conversation or of one person, newest or largest
-- first. The identifier is part of each order, so a page can resume exactly
-- where the last one ended when several files share a moment or a size.
CREATE INDEX attachments_room_created_idx ON attachments (room_id, created_at DESC, id DESC);
CREATE INDEX attachments_room_size_idx ON attachments (room_id, size_bytes DESC, id DESC);
CREATE INDEX attachments_uploader_created_idx ON attachments (uploader_id, created_at DESC, id DESC);
CREATE INDEX attachments_uploader_size_idx ON attachments (uploader_id, size_bytes DESC, id DESC);
