package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/seed"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestACallItCannotMakeSenseOfIsAUsageError(t *testing.T) {
	for _, args := range [][]string{nil, {"serve"}, {"migrate", "now"}} {
		var out bytes.Buffer
		if err := run(context.Background(), args, env(nil), &out); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want the usage error", args, err)
		}
	}
}

func TestWithoutADatabaseAddressItSaysSo(t *testing.T) {
	for _, command := range []string{"migrate", "seed"} {
		var out bytes.Buffer
		err := run(context.Background(), []string{command}, env(nil), &out)
		if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
			t.Errorf("run(%q) without DATABASE_URL = %v, want an error that names DATABASE_URL", command, err)
		}
	}
}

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
