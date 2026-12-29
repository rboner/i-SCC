-- The role the audience query runs as. It can read the customers and their
-- events and nothing else, and it cannot write anything. A rule only ever
-- becomes arguments of a fixed query; this role is the second net behind
-- that.
--
-- A role belongs to the whole server, not to one database. So it may exist
-- already, made by another database of this server, and two databases may
-- make it at the same moment: the one that comes second then gets one of the
-- two errors below, and both mean that the role is there.
do $$
begin
    create role scc_audience_reader nologin;
exception
    when duplicate_object or unique_violation then
        null;
end
$$;

-- The rights are per database. The application's own user needs none here:
-- in compose.yaml it owns the tables and is allowed to become any role. A
-- user with fewer rights would also need "grant scc_audience_reader to ...".
grant select on customers, customer_events to scc_audience_reader;
