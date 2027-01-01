-- An offer is written with its three fields, also when they are empty. A
-- version of a draft from before that has none of them, and would compare as
-- another offer than the same one written today: its texts would be taken
-- for stale.
update segment_versions set offer = '{"discount": "", "code": "", "ends": ""}'::jsonb || offer
where not (offer ?& array['discount', 'code', 'ends']);
