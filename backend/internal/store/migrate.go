// Package store holds the PostgreSQL schema and the code that applies it.
package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/*.sql
var embedded embed.FS

// migrationLock is the key of the advisory lock that lets one process migrate
// at a time. The number has no meaning; it only has to be the same everywhere.
const migrationLock int64 = 7300120291

// Migrate brings the database to the schema this build expects. It applies
// the files in migrations/ that the database has not seen yet, in the order of
// their names, each in a transaction of its own, and records them in the
// table schema_migrations. Running it again changes nothing.
//
// It refuses to go on when the database and the build disagree about the
// past: a file was changed after it was applied, an applied file is missing,
// or a new file sorts before one that was already applied. Each of these
// means that this database no longer matches a fresh one.
func Migrate(ctx context.Context, conn *pgx.Conn) error {
	files, err := fs.Sub(embedded, "migrations")
	if err != nil {
		return fmt.Errorf("open the embedded migrations: %w", err)
	}
	return migrate(ctx, conn, files)
}

func migrate(ctx context.Context, conn *pgx.Conn, files fs.FS) (err error) {
	unlock, err := lockMigrations(ctx, conn)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlock()) }()

	_, err = conn.Exec(ctx, `
		create table if not exists schema_migrations (
			name       text primary key,
			checksum   text not null,
			applied_at timestamptz not null default now()
		)`)
	if err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	applied, err := appliedMigrations(ctx, conn)
	if err != nil {
		return err
	}
	build, err := readMigrations(files)
	if err != nil {
		return err
	}
	lastApplied, err := checkApplied(applied, build)
	if err != nil {
		return err
	}
	for _, m := range build {
		if _, done := applied[m.name]; done {
			continue
		}
		if m.name < lastApplied {
			return fmt.Errorf("migration %s is new but sorts before %s, which was already applied", m.name, lastApplied)
		}
		if err := applyMigration(ctx, conn, m.name, m.body, m.checksum); err != nil {
			return err
		}
	}
	return nil
}

// lockMigrations waits for its turn. Several processes start at once and each
// calls Migrate. The lock belongs to this connection and makes the others wait
// until it is released.
func lockMigrations(ctx context.Context, conn *pgx.Conn) (unlock func() error, err error) {
	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", migrationLock); err != nil {
		return nil, fmt.Errorf("take the migration lock: %w", err)
	}
	return func() error {
		// The caller's context may have ended by now, and a call with an ended
		// context is refused before it is sent. The lock has to go all the
		// same, or everyone else waits until this connection is closed. So
		// the unlock gets a context that the caller cannot end.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(ctx, "select pg_advisory_unlock($1)", migrationLock); err != nil {
			return fmt.Errorf("release the migration lock: %w", err)
		}
		return nil
	}, nil
}

type migration struct{ name, body, checksum string }

// readMigrations returns the migrations of this build in their order.
func readMigrations(files fs.FS) ([]migration, error) {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("list the migrations: %w", err)
	}
	sort.Strings(names)
	all := make([]migration, len(names))
	for i, name := range names {
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", name, err)
		}
		sum := sha256.Sum256(body)
		all[i] = migration{name, string(body), hex.EncodeToString(sum[:])}
	}
	return all, nil
}

// checkApplied compares what was applied to the database with this build, and
// returns the last migration that was applied.
func checkApplied(applied map[string]string, build []migration) (last string, err error) {
	checksums := map[string]string{}
	for _, m := range build {
		checksums[m.name] = m.checksum
	}
	for name := range applied {
		if _, there := checksums[name]; !there {
			return "", fmt.Errorf("migration %s was applied to this database but is not in this build", name)
		}
		last = max(last, name)
	}
	for _, m := range build {
		if was, done := applied[m.name]; done && was != m.checksum {
			return "", fmt.Errorf("migration %s was changed after it was applied; add a new file instead", m.name)
		}
	}
	return last, nil
}

// Querier is a connection or a pool.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Current returns an error unless the database has exactly the migrations
// of this build, each with the content it has here. It changes nothing: a
// process that serves asks it whether `migrate` has run for this build.
func Current(ctx context.Context, db Querier) error {
	files, err := fs.Sub(embedded, "migrations")
	if err != nil {
		return fmt.Errorf("open the embedded migrations: %w", err)
	}
	return current(ctx, db, files)
}

func current(ctx context.Context, db Querier, files fs.FS) error {
	applied, err := appliedMigrations(ctx, db)
	if err != nil {
		return err
	}
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return fmt.Errorf("list the migrations: %w", err)
	}
	for _, name := range names {
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		sum := sha256.Sum256(body)
		was, done := applied[name]
		switch {
		case !done:
			return fmt.Errorf("migration %s has not been applied to this database", name)
		case was != hex.EncodeToString(sum[:]):
			return fmt.Errorf("migration %s was applied to this database with other content", name)
		}
		delete(applied, name)
	}
	for name := range applied {
		return fmt.Errorf("migration %s was applied to this database but is not in this build", name)
	}
	return nil
}

// appliedMigrations returns the checksum of every recorded migration by name.
func appliedMigrations(ctx context.Context, conn Querier) (map[string]string, error) {
	rows, err := conn.Query(ctx, "select name, checksum from schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()

	applied := make(map[string]string)
	for rows.Next() {
		var name, checksum string
		if err := rows.Scan(&name, &checksum); err != nil {
			return nil, fmt.Errorf("read schema_migrations: %w", err)
		}
		applied[name] = checksum
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	return applied, nil
}

// applyMigration runs one file and records it, in one transaction: a file
// that fails halfway leaves nothing behind.
func applyMigration(ctx context.Context, conn *pgx.Conn, name, body, checksum string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", name, err)
	}
	// After a commit the rollback does nothing and reports that the
	// transaction is closed. That is expected, so its error is not kept.
	defer func() { _ = tx.Rollback(ctx) }()

	// A file holds several statements. The simple query protocol takes them
	// in one call; the call runs inside the transaction opened above.
	if _, err := conn.PgConn().Exec(ctx, body).ReadAll(); err != nil {
		return fmt.Errorf("apply migration %s: %w", name, err)
	}
	if _, err := tx.Exec(ctx, "insert into schema_migrations (name, checksum) values ($1, $2)", name, checksum); err != nil {
		return fmt.Errorf("record migration %s: %w", name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration %s: %w", name, err)
	}
	return nil
}
