package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

// PostgreSQL's codes for "there is no such database", "the database exists
// already" and a row that breaks a unique index.
const (
	noSuchDatabase  = "3D000"
	databaseExists  = "42P04"
	uniqueViolation = "23505"
)

// EnsureDatabase creates the database that the URL names when the server does
// not have it yet. The PostgreSQL image creates one database, the
// application's; the provider brings its own.
func EnsureDatabase(ctx context.Context, databaseURL string) error {
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return fmt.Errorf("read the address of the provider's database: %w", err)
	}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err == nil {
		return conn.Close(ctx)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != noSuchDatabase {
		return fmt.Errorf("connect to the provider's database: %w", err)
	}

	// Every server has a database called postgres to connect to for this.
	admin := config.Copy()
	admin.Database = "postgres"
	conn, err = pgx.ConnectConfig(ctx, admin)
	if err != nil {
		return fmt.Errorf("connect to create the provider's database: %w", err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	_, err = conn.Exec(ctx, "create database "+pgx.Identifier{config.Database}.Sanitize())
	// Two processes that start together both get here. The one that comes
	// second gets one of these two errors, and both mean that it is there.
	if errors.As(err, &pgErr) && (pgErr.Code == databaseExists || pgErr.Code == uniqueViolation) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create the provider's database: %w", err)
	}
	return nil
}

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
