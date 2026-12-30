package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/seed"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// The path `docker compose up` takes: migrate, then seed, on an empty
// database. And once more, as on every later start.
func TestMigrateThenSeedFillsAnEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	url := testdb.New(t)
	database := env(map[string]string{"DATABASE_URL": url})

	said := func(command string) string {
		t.Helper()
		var out bytes.Buffer
		if err := run(ctx, []string{command}, database, &out); err != nil {
			t.Fatalf("scc %s: %v", command, err)
		}
		return out.String()
	}
	said("migrate")
	if got := said("seed"); !strings.Contains(got, "added") {
		t.Errorf("the first seed said %q, want it to say that it added customers", got)
	}

	conn := testdb.Connect(t, url)
	var customers int
	if err := conn.QueryRow(ctx, "select count(*) from customers").Scan(&customers); err != nil {
		t.Fatal(err)
	}
	if customers != seed.Customers {
		t.Fatalf("%d customers after migrate and seed, want %d", customers, seed.Customers)
	}

	said("migrate")
	if got := said("seed"); !strings.Contains(got, "nothing was added") {
		t.Errorf("the second seed said %q, want it to say that nothing was added", got)
	}
}
