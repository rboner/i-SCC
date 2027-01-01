-- How many messages the longest SMS of a text is charged as, measured for the
-- people it went to when it was written. It is null for an e-mail and for the
-- texts from before this column.
alter table content_versions add column parts integer check (parts > 0);
