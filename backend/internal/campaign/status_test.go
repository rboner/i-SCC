package campaign_test

import (
	"context"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/campaign"
)

// A campaign is read as it is at one moment. With one question for the
// campaign and another for its rows, an approval between the two would give
// a draft that has rows, which no campaign ever is.
func TestACampaignIsReadAtOneMoment(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	id := ready(t, conn)
	reader := &between{Conn: conn, then: func() {
		if _, err := campaign.Approve(ctx, conn, id, false, now); err != nil {
			t.Fatal(err)
		}
	}}
	status, err := campaign.Read(ctx, reader, id, now)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != "draft" || len(status.Deliveries) != 0 {
		t.Errorf("a campaign that was approved while it was read: status %q with the rows %v, want a draft without rows or an approved campaign with them", status.Status, status.Deliveries)
	}
	if reader.asked != 1 {
		t.Errorf("the database was asked %d times for one campaign, want once", reader.asked)
	}
}
