-- The sending path: one row for each message, the messages that still have
-- to be published to the broker, and the pause of a channel.
-- docs/delivery-states.md says which state follows which, and what a
-- transition writes. The checks below hold what one line of SQL can say of it.

create table deliveries (
    -- Also the idempotency key that the provider gets, the same for every
    -- repeat. Random, so that a key says nothing and is never used twice.
    id              uuid primary key default gen_random_uuid(),
    campaign_id     bigint not null references campaigns (id),
    customer_id     bigint not null references customers (id),
    channel         text not null check (channel in ('sms', 'email')),
    -- The address in its normal form, and the text as it is sent: both are
    -- fixed at the approval.
    address         text not null,
    subject         text,
    body            text not null,
    state           text not null default 'queued'
        check (state in ('queued', 'sending', 'retry_wait', 'sent', 'failed', 'dead', 'skipped')),
    last_error      text,
    -- Set after a timeout, a lost answer or a lease that ran out, and never
    -- cleared: "we cannot rule out that it arrived".
    maybe_delivered boolean not null default false,
    -- Which request for an attempt is the current one. Never goes down.
    attempt_no      integer not null default 1 check (attempt_no >= 1),
    -- Calls with an outcome since the approval or the last redrive.
    attempts        integer not null default 0 check (attempts between 0 and 6),
    next_attempt_at timestamptz not null,
    last_attempt_at timestamptz,
    finished_at     timestamptz,
    lease_token     uuid,
    lease_until     timestamptz,
    created_at      timestamptz not null default now(),
    -- One message for an address on a channel in a campaign, whatever happens.
    unique (campaign_id, channel, address),
    check (channel = 'email' or subject is null),
    -- A final state has its time, and an open one has none.
    check ((state in ('sent', 'failed', 'dead', 'skipped')) = (finished_at is not null)),
    -- A lease belongs to "sending" and to no other state.
    check ((state = 'sending') = (lease_token is not null)),
    check ((lease_token is null) = (lease_until is null))
);

-- The sweeper looks for leases that ran out, and for campaigns without an open row.
create index deliveries_leases on deliveries (lease_until) where state = 'sending';
create index deliveries_open on deliveries (campaign_id) where state in ('queued', 'sending', 'retry_wait');

create table outbox (
    id           bigint generated always as identity primary key,
    delivery_id  uuid not null references deliveries (id),
    exchange     text not null,
    routing_key  text not null,
    payload      jsonb not null,
    -- Only a repeat has one: the broker holds the message until then.
    deliver_at   timestamptz,
    created_at   timestamptz not null default now(),
    published_at timestamptz
);

-- The relay takes the oldest rows that are not published yet.
create index outbox_unpublished on outbox (id) where published_at is null;

create table channel_state (
    channel      text primary key check (channel in ('sms', 'email')),
    paused_until timestamptz
);

insert into channel_state (channel) values ('sms'), ('email');
