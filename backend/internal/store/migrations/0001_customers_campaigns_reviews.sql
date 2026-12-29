-- Customers and their consent, campaigns, what Claude and the marketer
-- produce for a campaign, and the review a marketer approves.
--
-- The tables of the sending path (deliveries, outbox, channel_state) are not
-- here. They come with the sending step, after its state machine is written.
--
-- A file in this folder is never edited after it has been applied anywhere:
-- store.Migrate compares its checksum and refuses a changed file.

create table customers (
    -- The seed supplies the ids. Nothing else creates a customer.
    id                 bigint primary key,
    first_name         text,
    last_name          text not null,
    -- An address is stored in its normal form (package address) or not at
    -- all. The checks are a second net for a writer that forgot to
    -- normalise. They hold the shape of the normal form, not all of it: a
    -- Turkish number without its country code, 5321110001, still passes.
    email              text check (email = lower(email) and email ~ '^[^[:space:]@]+@[^[:space:]@]+$'),
    phone              text check (phone ~ '^[1-9][0-9]{7,14}$'),
    city               text,
    birth_date         date not null,
    language           text not null,
    loyalty_tier       text not null,
    lifetime_spend_try numeric(12, 2) not null default 0 check (lifetime_spend_try >= 0)
);

create table customer_events (
    id          bigint generated always as identity primary key,
    customer_id bigint not null references customers (id),
    type        text not null check (type in ('visit', 'cart_add', 'purchase')),
    category    text,
    amount_try  numeric(12, 2) check (amount_try >= 0),
    occurred_at timestamptz not null
);

create index customer_events_by_customer on customer_events (customer_id, type, occurred_at);

-- Consent belongs to an address on a channel, not to a customer: two
-- customers who share a phone number share its consent. No row means no
-- consent.
create table channel_consents (
    channel    text not null check (channel in ('sms', 'email')),
    address    text not null,
    allowed    boolean not null,
    changed_at timestamptz not null default now(),
    primary key (channel, address),
    -- The same shapes as customers.phone and customers.email.
    check (
        case channel
            when 'sms' then address ~ '^[1-9][0-9]{7,14}$'
            else address = lower(address) and address ~ '^[^[:space:]@]+@[^[:space:]@]+$'
        end
    )
);

create table campaigns (
    id         bigint generated always as identity primary key,
    brief      text not null,
    status     text not null default 'draft' check (status in ('draft', 'sending', 'completed')),
    created_at timestamptz not null default now()
    -- The columns for the current versions are added at the end of this file,
    -- after the tables they point to.
);

-- One row per audience result: what Claude answered or what the marketer
-- edited. Rows are only ever added.
create table segment_versions (
    id              bigint generated always as identity primary key,
    campaign_id     bigint not null references campaigns (id),
    brief_hash      text not null,
    -- null is a valid answer: the brief named an audience that cannot be built.
    rule            jsonb,
    channels        text[] not null check (cardinality(channels) > 0 and channels <@ array['sms', 'email']),
    criteria        jsonb not null,
    offer           jsonb not null,
    origin          text not null check (origin in ('model', 'human')),
    -- Which model call produced the row. A stored answer is reused only when
    -- all five versions match, so a row from a model has all of them.
    model           text,
    effort          text,
    prompt_version  text,
    schema_version  text not null,
    catalog_version text not null,
    warnings        jsonb not null default '[]',
    created_at      timestamptz not null default now(),
    check (origin <> 'model' or (model is not null and effort is not null and prompt_version is not null))
);

-- One row per text for one channel. A row starts as 'generating', becomes
-- 'ready' or 'failed' once, and does not change after that.
create table content_versions (
    id                 bigint generated always as identity primary key,
    campaign_id        bigint not null references campaigns (id),
    segment_version_id bigint not null references segment_versions (id),
    channel            text not null check (channel in ('sms', 'email')),
    status             text not null check (status in ('generating', 'ready', 'failed')),
    subject            text,
    body               text,
    origin             text not null check (origin in ('model', 'human')),
    created_at         timestamptz not null default now(),
    check (status <> 'ready' or body is not null),
    check (channel = 'email' or subject is null)
);

-- What the marketer saw and approved: the versions, the moment the audience
-- was frozen, and every recipient with the hash of their text.
create table reviews (
    id                       bigint generated always as identity primary key,
    campaign_id              bigint not null references campaigns (id),
    segment_version_id       bigint not null references segment_versions (id),
    sms_content_version_id   bigint references content_versions (id),
    email_content_version_id bigint references content_versions (id),
    as_of                    timestamptz not null,
    fingerprint              text not null,
    recipients               jsonb not null,
    counts                   jsonb not null,
    acknowledgements         jsonb not null default '[]',
    expires_at               timestamptz not null,
    approved_at              timestamptz,
    created_at               timestamptz not null default now()
);

-- A campaign is approved at most once. A second approval, also one that
-- arrives at the same moment, fails here.
create unique index reviews_one_approved_per_campaign on reviews (campaign_id) where approved_at is not null;

-- One row per call to Claude. No customer data.
create table llm_calls (
    id             bigint generated always as identity primary key,
    step           text not null,
    model          text not null,
    prompt_version text not null,
    attempt        integer not null check (attempt >= 1),
    stop_reason    text,
    error_codes    text[] not null default '{}',
    input_tokens   integer,
    output_tokens  integer,
    latency_ms     integer,
    created_at     timestamptz not null default now()
);

alter table campaigns
    add column current_segment_version_id bigint references segment_versions (id),
    add column current_sms_content_version_id bigint references content_versions (id),
    add column current_email_content_version_id bigint references content_versions (id);

-- The one definition of who can be reached. One row per customer and channel:
-- the address, and why it cannot be used, or null when it can.
create view channel_reach as
select
    c.id       as customer_id,
    ch.channel as channel,
    a.address  as address,
    case
        when a.address is null then 'no_address'
        when not coalesce(cc.allowed, false) then 'no_consent'
    end        as unreachable_reason
from customers c
cross join (values ('sms'), ('email')) as ch (channel)
cross join lateral (
    select case ch.channel when 'sms' then c.phone else c.email end as address
) a
left join channel_consents cc on cc.channel = ch.channel and cc.address = a.address;
