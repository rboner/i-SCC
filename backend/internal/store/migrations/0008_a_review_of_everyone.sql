-- Whether the audience was every customer when the review was opened. The
-- request for the review had to say that this was meant, so an approval
-- compares it.
alter table reviews add column everyone boolean not null default false;
