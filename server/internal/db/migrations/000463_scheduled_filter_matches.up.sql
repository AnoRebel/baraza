/*
What the content filter matched in a scheduled message, kept until it is sent.

A message the filter flags or masks is reported to moderators, and one that is
scheduled is filtered as it is written. Nobody but its author may know of it
until it goes, so what matched waits here and is reported then.
*/
ALTER TABLE scheduled_messages ADD COLUMN filter_matched TEXT[] NOT NULL DEFAULT '{}';
