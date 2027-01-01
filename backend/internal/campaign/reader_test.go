package campaign_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// reader is a model that gives one answer to every brief, and does
// something first when it is asked.
type reader struct {
	answer llm.Answer
	err    error
	asked  int
	first  func()
	limit  time.Duration // what the call was given, and 0 for no limit
}

func (r *reader) Ask(ctx context.Context, _ llm.Request) (llm.Answer, error) {
	r.asked++
	if at, limited := ctx.Deadline(); limited {
		r.limit = time.Until(at)
	}
	if r.first != nil {
		r.first()
	}
	return r.answer, r.err
}

func (r *reader) asker() campaign.Asker {
	return campaign.Asker{Model: r, Config: audience.DefaultConfig(), As: "a-model"}
}

// The brief of these tests and its answer: a city that is known, a phrase
// that is not, and an offer.
const brief = "Oradaki podcast dinleyen müşterilere %10 indirim"

func phrase(text, role, verdict string, ids ...string) audience.Phrase {
	if ids == nil {
		ids = []string{}
	}
	return audience.Phrase{Text: text, Role: role, Verdict: verdict, ConditionIDs: ids}
}

func answering(t *testing.T, scope string, rule *segment.Rule, phrases ...audience.Phrase) *reader {
	t.Helper()
	discount := "%10"
	encoded, err := json.Marshal(map[string]any{
		"criteria": phrases, "scope": scope, "rule": rule, "channels": both,
		"offer": map[string]*string{"discount": &discount, "code": nil, "ends": nil},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &reader{answer: llm.Answer{Text: string(encoded), StopReason: llm.EndTurn, InputTokens: 100, OutputTokens: 50}}
}

func halfKnown(t *testing.T) *reader {
	return answering(t, "filtered", in(here).Rule, phrase("Oradaki", "audience", "mapped", "c1"),
		phrase("podcast dinleyen müşterilere", "audience", "unsupported"), phrase("%10 indirim", "offer", "mapped"))
}

func draftWith(t *testing.T, conn *pgx.Conn, brief string) int64 {
	t.Helper()
	id, err := campaign.Create(context.Background(), conn, brief)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func readBrief(t *testing.T, conn *pgx.Conn, r *reader, id int64) campaign.Reading {
	t.Helper()
	reading, err := campaign.ReadBrief(context.Background(), conn, r.asker(), id, false, now)
	if err != nil {
		t.Fatal(err)
	}
	return reading
}

func problem(err error) string {
	var invalid *campaign.Invalid
	if errors.As(err, &invalid) {
		return strings.Join(invalid.Problems, "; ")
	}
	return ""
}

// texts gives a campaign its two texts.
func texts(t *testing.T, conn *pgx.Conn, id int64) {
	t.Helper()
	for channel, subject := range map[string]string{broker.SMS: "", broker.Email: "Offer"} {
		if _, err := campaign.SetContent(context.Background(), conn, id, channel, subject, "hello", now); err != nil {
			t.Fatal(err)
		}
	}
}
