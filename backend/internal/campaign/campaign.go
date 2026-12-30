// Package campaign holds what a marketer does with a campaign before it is
// sent: a brief, the rule of its audience, a text for each channel, and the
// approval, which writes the rows of the sending path.
//
// This is the plain form of it. The rule and the texts are written by a
// person; the model that proposes them, the checks of a text, and the review
// that an approval is bound to come later, and add to this without changing
// what an approval writes.
//
// audience.go has a brief read and rule.go takes a rule from a person, both as
// a version of version.go. content.go sets a text, approve.go sends, with
// recipients.go for who gets a message, and status.go reads a campaign.
package campaign

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/content"
)

// The errors a caller can do something about.
var (
	// ErrNotFound: there is no campaign with this id.
	ErrNotFound = errors.New("there is no such campaign")
	// ErrApproved: the campaign was approved, and nothing of it changes any more.
	ErrApproved = errors.New("the campaign is approved, and nothing of it can be changed")
	// ErrEmpty: nobody would get a message.
	ErrEmpty = errors.New("nobody would get a message: a campaign without a recipient cannot be approved")
	// ErrEveryone: the audience is every customer or nearly, and the request
	// for the review did not say so.
	ErrEveryone = errors.New("the audience is every customer, or at least nine in ten: the request for the review has to say that this is meant, with \"everyone\": true")
	// ErrApprovedOther: the campaign was approved, and from another review
	// than the one that is named.
	ErrApprovedOther = errors.New("the campaign was approved from another review than the one named: what was sent may not be what that one showed")
)

// Invalid is a request that cannot be taken as it is, with what is wrong
// with it, in words for the person who made it.
type Invalid struct {
	Problems []string
	// OfText says that the problems are those of a text. They are in the
	// language of the person who writes it, as everything said about a text.
	OfText bool
}

func (e *Invalid) Error() string { return strings.Join(e.Problems, "; ") }

func invalid(format string, args ...any) error {
	return &Invalid{Problems: []string{fmt.Sprintf(format, args...)}}
}

// storable says whether PostgreSQL can hold a text: it takes no NUL, and
// nothing that is not UTF-8.
func storable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// holdsNUL says whether a JSON text has the escape of a NUL in one of its
// strings, which PostgreSQL does not take into a jsonb column.
func holdsNUL(encoded []byte) bool {
	for i := 0; i < len(encoded); i++ {
		if encoded[i] != '\\' {
			continue
		}
		if bytes.HasPrefix(encoded[i:], []byte(`\u0000`)) {
			return true
		}
		i++ // what follows a backslash belongs to it
	}
	return false
}

// DB is a pool.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Create makes a campaign from a brief. It is a draft until it is approved.
func Create(ctx context.Context, db DB, brief string) (id int64, err error) {
	brief, err = checkBrief(brief)
	if err != nil {
		return 0, err
	}
	err = within(ctx, db, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "insert into campaigns (brief) values ($1) returning id", brief).Scan(&id)
	})
	return id, err
}

// draft locks a campaign and returns its brief. It fails when there is no
// such campaign and when it is approved.
func draft(ctx context.Context, tx pgx.Tx, id int64) (brief string, err error) {
	var status string
	err = tx.QueryRow(ctx, "select brief, status from campaigns where id = $1 for update", id).Scan(&brief, &status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", ErrNotFound
	case err != nil:
		return "", fmt.Errorf("read campaign %d: %w", id, err)
	case status != "draft":
		return "", ErrApproved
	}
	return brief, nil
}

// within runs f in a transaction, and commits when f returns no error.
func within(ctx context.Context, db DB, f func(pgx.Tx) error) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		// After a commit this does nothing. It does not end with the caller's
		// context, which may be over by now, and it has a limit of its own.
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(undo)
	}()
	if err := f(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// asInvalid returns the problems of a text as an error, or nil without any.
func asInvalid(problems []content.Problem) error {
	if len(problems) == 0 {
		return nil
	}
	wrong := &Invalid{OfText: true}
	for _, p := range problems {
		if p.Example != "" {
			p.Text += " En uzun örnek: " + p.Example
		}
		wrong.Problems = append(wrong.Problems, p.Text)
	}
	return wrong
}
