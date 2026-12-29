// Command scc is the one binary of the backend. What it does is chosen by its
// first argument.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/seed"
	"github.com/rboner/i-SCC/backend/internal/store"
)

const usage = `usage: scc <command>

  migrate   bring the database to the schema of this build
  seed      fill an empty database with made-up customers

Both read the address of the database from DATABASE_URL.
`

// errUsage marks a call that the binary cannot make sense of.
var errUsage = errors.New("usage")

func main() {
	err := run(context.Background(), os.Args[1:], os.Getenv, os.Stdout)
	switch {
	case errors.Is(err, errUsage):
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, "scc:", err)
		os.Exit(1)
	}
}

// run does what main does, with everything it touches passed in, so that a
// test can call it.
func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	if len(args) != 1 {
		return errUsage
	}
	switch args[0] {
	case "migrate":
		return withDatabase(ctx, getenv, func(conn *pgx.Conn) error {
			if err := store.Migrate(ctx, conn); err != nil {
				return err
			}
			_, err := fmt.Fprintln(out, "migrate: the database has the schema of this build")
			return err
		})
	case "seed":
		return withDatabase(ctx, getenv, func(conn *pgx.Conn) error {
			did, err := seed.Run(ctx, conn, time.Now())
			if err != nil {
				return err
			}
			message := "seed: the database has customers already, nothing was added"
			if did {
				message = fmt.Sprintf("seed: added %d customers with their consent and events", seed.Customers)
			}
			_, err = fmt.Fprintln(out, message)
			return err
		})
	default:
		return errUsage
	}
}

// withDatabase connects, runs do and closes the connection.
func withDatabase(ctx context.Context, getenv func(string) string, do func(*pgx.Conn) error) (err error) {
	url := getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is not set")
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("connect to the database: %w", err)
	}
	defer func() {
		// Close with a context of its own: the caller's may have ended.
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if closeErr := conn.Close(closeCtx); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close the connection: %w", closeErr))
		}
	}()
	return do(conn)
}
