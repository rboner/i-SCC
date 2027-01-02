package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/campaign"
	"github.com/rboner/i-SCC/backend/internal/content"
)

// code checks the word by which a page knows what went wrong.
func (b *bench) code(answer map[string]any, want string) {
	b.t.Helper()
	if answer["code"] != want {
		b.t.Errorf("code %v, want %q: %v", answer["code"], want, answer)
	}
}

// reviewed opens a review of campaign 1 and returns the approval of it, with
// everything it lists accepted: what a page does between two clicks.
func (b *bench) reviewed(body string) string {
	b.t.Helper()
	r := b.expect("the review", "POST", "/api/campaigns/1/review", body, http.StatusCreated)
	return fmt.Sprintf(`{"review": %v, "accepted": true}`, r["id"])
}

// The way to an approval and what stops it, as a page meets it: a list to
// accept, a review that is not the newest, and a difference with names.
func TestAReviewAndItsApproval(t *testing.T) {
	b := start(t)
	b.ready("İstanbul'daki müşterilere %10 indirim, kod SES10.")
	for _, channel := range []string{"sms", "email"} {
		b.expect("the text", "PUT", "/api/campaigns/1/content/"+channel, map[string]string{"sms": smsText, "email": mailText}[channel], http.StatusOK)
	}
	var customers float64
	if err := b.db.QueryRow(context.Background(), "select count(*) from customers").Scan(&customers); err != nil {
		t.Fatal(err)
	}
	reach := b.expect("the reach", "GET", "/api/campaigns/1/reach", "", http.StatusOK)
	if conditions, _ := reach["conditions"].(map[string]any); reach["matched"] != float64(2) || reach["customers"] != customers || len(conditions) != 1 {
		t.Errorf("the reach: %v", reach)
	}
	// The page sees by it whether the numbers are those of the rule that it shows.
	if now := b.expect("the campaign", "GET", "/api/campaigns/1", "", http.StatusOK); reach["version"] == nil || reach["version"] != now["version"] {
		t.Errorf("the reach is of version %v, and the campaign has %v", reach["version"], now["version"])
	}
	r := b.expect("the review", "POST", "/api/campaigns/1/review", `{}`, http.StatusCreated)
	list, _ := r["to_accept"].([]any)
	channels, _ := r["channels"].(map[string]any)
	sms, _ := channels["sms"].(map[string]any)
	counts, _ := sms["counts"].(map[string]any)
	longest, _ := sms["longest"].(map[string]any)
	if len(list) != 4 || counts["sending"] != float64(2) || sms["most_parts"] != float64(1) || !strings.Contains(fmt.Sprint(longest["body"]), "Merhaba") || r["expires_at"] == nil {
		t.Errorf("the review: %v", r)
	}
	approve := func(accepted bool) string { return fmt.Sprintf(`{"review": %v, "accepted": %v}`, r["id"], accepted) }
	b.code(b.expect("without accepting", "POST", "/api/campaigns/1/approve", approve(false), http.StatusUnprocessableEntity), "not_accepted")
	b.code(b.expect("another review", "POST", "/api/campaigns/1/approve", `{"review": 999, "accepted": true}`, http.StatusConflict), "review_over")
	if _, err := b.db.Exec(context.Background(), "update channel_consents set allowed = false where channel = 'sms' and address = (select phone from customers where id = 1)"); err != nil {
		t.Fatal(err)
	}
	refused := b.expect("somebody has left", "POST", "/api/campaigns/1/approve", approve(true), http.StatusConflict)
	b.code(refused, "changed")
	changed, _ := refused["changed"].(map[string]any)
	left, _ := changed["left"].([]any)
	if len(left) != 1 || changed["left_count"] != float64(1) || changed["joined_count"] != float64(0) || !strings.Contains(fmt.Sprint(left[0]), "name:") {
		t.Errorf("the difference: %v", refused)
	}
	// Each kind of difference has its own words in the answer.
	differs := func(what string, change func(), want string) {
		t.Helper()
		body := b.reviewed(`{}`)
		change()
		refused := b.expect(what, "POST", "/api/campaigns/1/approve", body, http.StatusConflict)
		changed, _ := refused["changed"].(map[string]any)
		joined, _ := changed["joined"].([]any)
		if got := fmt.Sprintf("%v left, %v joined, %d by name, %v texts, edited %v", changed["left_count"], changed["joined_count"], len(joined), changed["texts"], changed["edited"]); got != want || changed["everyone"] != false {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	do := func(sql string) func() {
		return func() {
			t.Helper()
			if _, err := b.db.Exec(context.Background(), sql); err != nil {
				t.Fatal(err)
			}
		}
	}
	differs("somebody has come", do("update channel_consents set allowed = true"), "0 left, 1 joined, 1 by name, 0 texts, edited false")
	differs("a name", do("update customers set first_name = 'Derya' where id = 1"), "0 left, 0 joined, 0 by name, 1 texts, edited false")
	differs("the offer", func() {
		b.expect("another offer", "PUT", "/api/campaigns/1/segment", strings.TrimSuffix(rule, "}")+`, "offer": {"discount": "%5", "code": "", "ends": ""}}`, http.StatusOK)
	}, "0 left, 0 joined, 0 by name, 0 texts, edited true")
	b.code(b.expect("a review of the audience before that", "POST", "/api/campaigns/1/review", `{"version": 1}`, http.StatusConflict), "moved")
	// Everybody moves to İstanbul, and back.
	body := b.reviewed(`{}`)
	do("create table lived as select id, city from customers; update customers set city = 'İstanbul'")()
	refused = b.expect("everybody has come", "POST", "/api/campaigns/1/approve", body, http.StatusConflict)
	if changed, _ := refused["changed"].(map[string]any); changed["everyone"] != true || changed["everyone_now"] != true {
		t.Errorf("everybody has come: %v", refused)
	}
	do("update customers c set city = l.city from lived l where l.id = c.id")()
	b.expect("the approval", "POST", "/api/campaigns/1/approve", b.reviewed(`{}`), http.StatusOK)
	settings := b.expect("the catalogue", "GET", "/api/catalog", "", http.StatusOK)
	values, _ := settings["values"].(map[string]any)
	measured, _ := settings["text"].(map[string]any)
	if cities, _ := values["city"].([]any); len(values) != 4 || len(cities) == 0 || measured["sms"] != float64(160) || measured["subject"] != float64(80) || measured["first_name"] != "{{first_name}}" || settings["brief"] != float64(campaign.MaxBrief) ||
		fmt.Sprint(settings["most"]) != "map[age:120 min_count:1000 within_days:365]" {
		t.Errorf("the catalogue: %v", settings)
	}
	// What the page counts along with is what the system adds.
	for name, want := range map[string]string{"neutral": content.Neutral, "opt_out": content.OptOut, "store": content.Store} {
		if measured[name] != want {
			t.Errorf("the page is told that %s is %q, want %q", name, measured[name], want)
		}
	}
	all := b.expect("the list", "GET", "/api/campaigns", "", http.StatusOK)
	if entries, _ := all["campaigns"].([]any); len(entries) != 1 || !strings.Contains(fmt.Sprint(entries[0]), "status:sending") {
		t.Errorf("the list: %v", all)
	}
}
