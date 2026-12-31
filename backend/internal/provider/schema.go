package provider

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The provider is somebody else's service, so it keeps its data in a database
// of its own and shares no table with the application.
//
// accepted_keys: one row per message the provider took. The primary key is
// what makes a repeat harmless.
// requests: every request that arrived, also one that was refused, with the
// moment it arrived and what the provider answered.
// controls: an outage or a throttle that a command has switched on.
const schema = `
create table if not exists accepted_keys (
    key         text primary key,
    channel     text not null,
    address     text not null,
    fingerprint text not null,
    accepted_at timestamptz not null
);

create table if not exists requests (
    id            bigint generated always as identity primary key,
    arrived_at    timestamptz not null,
    channel       text not null,
    key           text not null,
    address       text not null,
    result        text not null,
    status        int not null,
    lost_response boolean not null default false
);

create index if not exists requests_by_key on requests (key, id);

create table if not exists controls (
    channel        text primary key,
    outage_until   timestamptz,
    throttle_until timestamptz
);
`

// CreateSchema creates the provider's tables where they are missing.
func CreateSchema(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, schema); err != nil {
		return fmt.Errorf("create the provider's tables: %w", err)
	}
	return nil
}

// Reader is the role that may read the record and nothing else.
const Reader = "provider_reader"

// AllowReading creates the role Reader with a password, or gives it that
// password, and lets it read what was accepted and what was asked. Whoever
// compares the record with the application logs in as it.
func AllowReading(ctx context.Context, pool *pgxpool.Pool, password string) error {
	// A role takes no argument in its statement, so PostgreSQL quotes the
	// password itself.
	var set string
	if err := pool.QueryRow(ctx, "select format('alter role "+Reader+" with login password %L', $1::text)", password).Scan(&set); err != nil {
		return fmt.Errorf("quote the password of the reader: %w", err)
	}
	for _, sql := range []string{
		`do $$ begin create role ` + Reader + `; exception when duplicate_object or unique_violation then null; end $$`,
		set,
		"grant select on accepted_keys, requests to " + Reader,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			// Not the error of PostgreSQL's log line: it could hold the statement.
			return fmt.Errorf("let the reader of the record in: %w", err)
		}
	}
	return nil
}
