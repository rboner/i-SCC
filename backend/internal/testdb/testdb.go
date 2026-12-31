// Package testdb gives a test a PostgreSQL database of its own, on the server
// that `make test` starts. Tests of different packages run at the same time;
// with one shared database they would empty each other's tables.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

// New creates an empty database and returns the URL to connect to it. The
// database is dropped when the test ends. Without a server the test fails. It
// does not skip: a skipped test looks like a passed one.
func New(t *testing.T) string {
	t.Helper()
	server := os.Getenv("TEST_DATABASE_URL")
	if server == "" {
		t.Fatal("TEST_DATABASE_URL is not set. These tests need a real PostgreSQL; `make test` starts one.")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, server)
	if err != nil {
		t.Fatalf("connect to PostgreSQL: %v", err)
	}

	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		t.Fatalf("make a database name: %v", err)
	}
	// Letters and digits only, so the name needs no quoting rules.
	name := "t_" + hex.EncodeToString(random)
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	t.Cleanup(func() {
		// "force" ends connections that a failed test left open.
		if _, err := admin.Exec(ctx, "drop database "+name+" with (force)"); err != nil {
			t.Errorf("drop database %s: %v", name, err)
		}
		if err := admin.Close(ctx); err != nil {
			t.Errorf("close the connection: %v", err)
		}
	})

	u, err := url.Parse(server)
	if err != nil {
		t.Fatalf("TEST_DATABASE_URL is not a URL: %v", err)
	}
	u.Path = "/" + name
	return u.String()
}

// Connect opens a connection that is closed when the test ends.
func Connect(t *testing.T, databaseURL string) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect to PostgreSQL: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(ctx); err != nil {
			t.Errorf("close the connection: %v", err)
		}
	})
	return conn
}
