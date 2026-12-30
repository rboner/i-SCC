package provider

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// known says whether the key of a request was accepted before, and what the
// request gets then.
func (s *Server) known(ctx context.Context, req request) (v verdict, found bool, err error) {
	var first string
	err = s.pool.QueryRow(ctx, "select fingerprint from accepted_keys where key = $1", req.key).Scan(&first)
	if errors.Is(err, pgx.ErrNoRows) {
		return verdict{}, false, nil
	}
	if err != nil {
		return verdict{}, false, err
	}
	return repeat(first, req), true, nil
}

// repeat is the verdict on a request whose key was accepted before: the first
// answer again, or a conflict when it is another message.
func repeat(first string, req request) verdict {
	if first != req.message.fingerprint() {
		return conflict
	}
	return replayed
}

// insertKey accepts a request. Accepting is inserting the key: of two requests
// that come together with one key, one inserts and the other finds the key
// taken. The line of the record is in the same transaction, so that no key
// exists without it.
func (s *Server) insertKey(ctx context.Context, req request, lost bool) (verdict, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return verdict{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx,
		`insert into accepted_keys (key, channel, address, fingerprint, accepted_at)
		 values ($1, $2, $3, $4, $5) on conflict (key) do nothing`,
		req.key, req.message.Channel, req.message.Address, req.message.fingerprint(), req.arrived)
	if err != nil {
		return verdict{}, err
	}
	v := accepted
	if tag.RowsAffected() == 0 {
		var first string
		if err := tx.QueryRow(ctx, "select fingerprint from accepted_keys where key = $1", req.key).Scan(&first); err != nil {
			return verdict{}, err
		}
		v, lost = repeat(first, req), false
	}
	if err := writeDown(ctx, tx, req, v, lost); err != nil {
		return verdict{}, err
	}
	return v, tx.Commit(ctx)
}

// writeDown adds the line of a request to the record. db is the pool or a
// transaction.
func writeDown(ctx context.Context, db interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}, req request, v verdict, lost bool) error {
	_, err := db.Exec(ctx,
		`insert into requests (arrived_at, channel, key, address, result, status, lost_response)
		 values ($1, $2, $3, $4, $5, $6, $7)`,
		req.arrived, req.message.Channel, req.key, req.message.Address, v.result, v.status, lost)
	return err
}
