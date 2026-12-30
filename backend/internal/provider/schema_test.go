package provider

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/testdb"
)

func TestEnsureDatabase(t *testing.T) {
	ctx := context.Background()
	base := testdb.New(t)
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(u.Path, "/") + "_provider"
	u.Path = "/" + name
	t.Cleanup(func() {
		conn, err := pgx.Connect(ctx, base)
		if err != nil {
			t.Errorf("connect to remove %s: %v", name, err)
			return
		}
		defer func() { _ = conn.Close(ctx) }()
		if _, err := conn.Exec(ctx, "drop database if exists "+name+" with (force)"); err != nil {
			t.Errorf("remove %s: %v", name, err)
		}
	})

	// Several providers start together on a server that does not have the database.
	errs := make([]error, 4)
	var done sync.WaitGroup
	for i := range errs {
		done.Add(1)
		go func() {
			defer done.Done()
			errs[i] = EnsureDatabase(ctx, u.String())
		}()
	}
	done.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("start %d: %v", i, err)
		}
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := CreateSchema(ctx, pool); err != nil {
		t.Fatalf("the database is there, but its tables cannot be made: %v", err)
	}
	// With the database and its tables there, both do nothing.
	if err := EnsureDatabase(ctx, u.String()); err != nil {
		t.Errorf("a second start: %v", err)
	}
	if err := CreateSchema(ctx, pool); err != nil {
		t.Errorf("a second start: %v", err)
	}
}
