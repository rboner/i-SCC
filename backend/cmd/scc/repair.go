package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/address"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/deadletter"
	"github.com/rboner/i-SCC/backend/internal/delivery"
)

// clearWait is how long a redrive waits for the broker while it clears the
// dead letter queues. The rows are back by then.
const clearWait = 2 * time.Minute

// redrive puts the dead rows of a campaign back and clears the dead letter
// queues of what that made stale.
func redrive(ctx context.Context, getenv func(string) string, out io.Writer, args []string) error {
	id, err := campaignNumber(args, 1)
	if err != nil {
		return err
	}
	amqpURL := getenv("AMQP_URL")
	if amqpURL == "" {
		return errors.New("AMQP_URL is not set")
	}
	return withDatabase(ctx, getenv, func(conn *pgx.Conn) error {
		back, err := delivery.Redrive(ctx, conn, id, time.Now())
		if err != nil {
			return fmt.Errorf("campaign %d: %w", id, err)
		}
		if _, err := fmt.Fprintf(out, "dlq-redrive: campaign %d has %s back in the queue\n", id, perChannel(back)); err != nil {
			return err
		}
		if err := clear(ctx, amqpURL, conn, out); err != nil {
			return fmt.Errorf("the rows are back, and stale messages may be left in a dead letter queue, which the next redrive drops: %w", err)
		}
		return nil
	})
}

// clear clears the dead letter queues of all channels. The client waits for
// the broker without a limit, so it runs aside.
func clear(ctx context.Context, amqpURL string, db delivery.Reader, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, clearWait)
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		conn, err := broker.Dial(amqpURL)
		if err != nil {
			ended <- fmt.Errorf("connect to the broker: %w", err)
			return
		}
		defer within(closeWait, func() { _ = conn.Close() })
		for _, channel := range []string{broker.SMS, broker.Email} {
			done, err := deadletter.Clear(ctx, conn, db, channel, slog.New(slog.NewTextHandler(out, nil)))
			if err != nil {
				ended <- err
				return
			}
			if _, err := fmt.Fprintf(out, "dlq-redrive: %s dropped %d stale messages and kept %d of rows that are dead\n", broker.DeadLetterQueue(channel), done.Dropped, done.Kept); err != nil {
				ended <- err
				return
			}
		}
		ended <- nil
	}()
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
	}
	// Its time is over, or somebody stopped it. The clearing ends with the
	// context at its next question to the database, and is waited for: the
	// connection it uses is closed after this. Only a broker that says
	// nothing holds it longer.
	select {
	case err := <-ended:
		return err
	case <-time.After(closeWait):
		return fmt.Errorf("the broker does not answer: %w", ctx.Err())
	}
}

// republish asks again for the attempts of a campaign that are overdue.
func republish(ctx context.Context, getenv func(string) string, out io.Writer, args []string) error {
	id, err := campaignNumber(args, 2)
	if err != nil {
		return err
	}
	seconds, err := strconv.Atoi(args[1])
	if err != nil || seconds < 1 || seconds > 1_000_000 {
		return fmt.Errorf("%w: %q is no number of seconds from 1 to 1000000", errUsage, args[1])
	}
	return withDatabase(ctx, getenv, func(conn *pgx.Conn) error {
		asked, err := delivery.Republish(ctx, conn, id, time.Duration(seconds)*time.Second, time.Now())
		if err != nil {
			return fmt.Errorf("campaign %d: %w", id, err)
		}
		_, err = fmt.Fprintf(out, "republish-overdue: campaign %d has asked again for %s, due for more than %d seconds\n", id, perChannel(asked), seconds)
		return err
	})
}

// withdrawConsent takes back the consent for an address, as the customer
// would: a message that no worker has claimed yet does not go out.
func withdrawConsent(ctx context.Context, getenv func(string) string, out io.Writer, args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return errUsage
	}
	// An address says by its form which channel it is for.
	channel, normal, ok := broker.SMS, "", false
	if strings.Contains(args[0], "@") {
		channel = broker.Email
		normal, ok = address.Email(args[0])
	} else {
		normal, ok = address.Phone(args[0])
	}
	if !ok {
		return errors.New("that is no e-mail address and no phone number")
	}
	return withDatabase(ctx, getenv, func(conn *pgx.Conn) error {
		_, err := conn.Exec(ctx,
			`insert into channel_consents (channel, address, allowed) values ($1, $2, false)
			 on conflict (channel, address) do update set allowed = false, changed_at = now()`, channel, normal)
		if err != nil {
			return fmt.Errorf("take back the consent: %w", err)
		}
		var customers int
		if err := conn.QueryRow(ctx, "select count(*) from channel_reach where channel = $1 and address = $2", channel, normal).Scan(&customers); err != nil {
			return fmt.Errorf("count the customers of the address: %w", err)
		}
		_, err = fmt.Fprintf(out, "withdraw-consent: no %s goes to that address any more; it belongs to %d customers\n", map[string]string{broker.SMS: "SMS", broker.Email: "e-mail"}[channel], customers)
		return err
	})
}

// campaignNumber reads the first of want arguments.
func campaignNumber(args []string, want int) (int64, error) {
	if len(args) != want {
		return 0, errUsage
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id < 1 {
		return 0, fmt.Errorf("%w: %q is no number of a campaign", errUsage, args[0])
	}
	return id, nil
}

func perChannel(n map[string]int) string {
	return fmt.Sprintf("%d SMS and %d e-mails", n[broker.SMS], n[broker.Email])
}
