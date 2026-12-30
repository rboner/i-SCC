-- Why a text cannot be sent, as it was found for the people it was written
-- for. Measured again later, without their names, a text that was too long
-- for one of them would have nothing wrong with it.
alter table content_versions add column problems jsonb not null default '[]';
