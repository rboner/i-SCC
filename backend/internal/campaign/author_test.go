package campaign_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

func author(r *reader) campaign.Author {
	return campaign.Author{Model: r, Config: writer.DefaultConfig(), As: "a-writer"}
}

func writing(t *testing.T, fields map[string]string) *reader {
	t.Helper()
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return &reader{answer: llm.Answer{Text: string(encoded), StopReason: llm.EndTurn}}
}

// withAudience makes a draft for the customers of the first city, by both
// channels, with an offer.
func withAudience(t *testing.T, conn *pgx.Conn) int64 {
	t.Helper()
	id := draftWith(t, conn, brief)
	if _, _, err := campaign.SetSegment(context.Background(), conn, id, in(here), both, &audience.Offer{Discount: "%10 indirim"}, now); err != nil {
		t.Fatal(err)
	}
	return id
}

func start(t *testing.T, conn *pgx.Conn, id int64, channel string) *campaign.Writing {
	t.Helper()
	w, err := campaign.StartWriting(context.Background(), conn, id, channel, now)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func quietly(writer.Event) {}

func look(t *testing.T, conn *pgx.Conn, id int64, at time.Time) campaign.Status {
	t.Helper()
	status, err := campaign.Read(context.Background(), conn, id, at)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

type modelFunc func(context.Context, llm.Request) (llm.Answer, error)

func (f modelFunc) Ask(ctx context.Context, r llm.Request) (llm.Answer, error) { return f(ctx, r) }
