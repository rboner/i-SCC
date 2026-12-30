// Command scc is the one binary of the backend. What it does is chosen by its
// first argument.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/seed"
	"github.com/rboner/i-SCC/backend/internal/store"
)

const usage = `usage: scc <command>

  migrate                       bring the database to the schema of this build
  seed                          fill an empty database with made-up customers
  api                           serve the HTTP API
  api-health                    fail unless the API is ready
  worker                        publish the outbox and send what the queues hold
  worker-health                 fail unless the worker answers
  llm-mock                      run the stand-in for the Claude API
  eval                          measure the model with the cases of internal/eval
  eval-cases                    only check the cases, and ask no model
  provider                      run the mock of the SMS and e-mail provider
  provider-health               fail unless the provider answers
  dlq-redrive <campaign>        put the dead messages of a campaign back
  republish-overdue <campaign> <seconds>
                                ask again for messages due for longer than that
  withdraw-consent <address>    take back the consent for an address
  reconcile <campaign>          compare a campaign with the provider's record
  outage <channel> <seconds>    close the provider for that long
  throttle <channel> <seconds>  make the provider answer 429 for that long

The commands read the address of the database from DATABASE_URL, provider from
PROVIDER_DATABASE_URL. api, worker, dlq-redrive and reconcile also need
AMQP_URL, worker PROVIDER_URL, and reconcile PROVIDER_RECORD_URL. api has a brief read by the mock at LLM_MOCK_URL, or with
LLM_MODE=real by Claude with ANTHROPIC_API_KEY, and eval asks the same one.
eval works in a database of its own on the server of DATABASE_URL and writes
to the folder EVAL_OUT; EVAL_APART is a folder with more briefs, and
EVAL_MAX_USD ends a run that has cost that much. A channel is sms, email or
all, and zero seconds end an outage or a throttle.
`

// errUsage marks a call that the binary cannot make sense of.
var errUsage = errors.New("usage")

func main() {
	// A signal to stop ends the context, and a command that serves stops
	// taking requests and finishes the ones it has.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	stop()
	switch {
	case errors.Is(err, errUsage):
		if err != errUsage { //nolint:errorlint // is there more to say than how it is used?
			fmt.Fprintln(os.Stderr, "scc:", err)
		}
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
	if len(args) == 0 {
		return errUsage
	}
	switch command := args[0]; command {
	case "outage", "throttle":
		return providerControl(ctx, getenv, out, command, args[1:])
	case "dlq-redrive":
		return redrive(ctx, getenv, out, args[1:])
	case "republish-overdue":
		return republish(ctx, getenv, out, args[1:])
	case "reconcile":
		return reconcileCampaign(ctx, getenv, out, args[1:])
	case "withdraw-consent":
		return withdrawConsent(ctx, getenv, out, args[1:])
	}
	if len(args) != 1 {
		return errUsage
	}
	switch args[0] {
	case "api":
		return serveAPI(ctx, getenv, out)
	case "api-health":
		return apiHealth(ctx, getenv)
	case "worker-health":
		at := getenv("WORKER_URL")
		if at == "" {
			at = "http://127.0.0.1:" + workerPort
		}
		return askHealth(ctx, "worker", at, "/healthz")
	case "worker":
		return serveWorker(ctx, getenv, out)
	case "llm-mock":
		return serveLLMMock(ctx, getenv, out)
	case "eval", "eval-cases":
		return runEval(ctx, getenv, out, args[0] == "eval")
	case "provider":
		return serveProvider(ctx, getenv, out)
	case "provider-health":
		return providerHealth(ctx, getenv)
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

// setting returns a value of the environment that has to be there.
func setting(getenv func(string) string, name string) (string, error) {
	if value := getenv(name); value != "" {
		return value, nil
	}
	return "", fmt.Errorf("%s is not set", name)
}
