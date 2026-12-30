-- What the marketer has to accept before the campaign can be approved, as the
-- review showed it. What was accepted is in acknowledgements.
alter table reviews add column to_accept jsonb not null default '[]';

-- The current review of a campaign is its newest one.
create index reviews_by_campaign on reviews (campaign_id, id desc);
