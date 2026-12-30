package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The brief that the task itself gives, word for word, from the brief to the
// provider. It has to be read as it is meant: a cart that was left in the last
// thirty days, and one city, with nothing to ask and nothing to warn about.
func TestTheBriefOfTheTask(t *testing.T) {
	const brief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."
	ctx := context.Background()
	s := newStage(t)
	for _, sql := range []string{
		`insert into customers (id, first_name, last_name, birth_date, language, loyalty_tier, city, phone, email) values
		   (2, 'Ada', 'Meant',     '1990-01-01', 'tr', 'gold', 'İstanbul', '905321110002', 'two@example.com'),
		   (3, 'Can', 'Bought',    '1990-01-01', 'tr', 'gold', 'İstanbul', '905321110003', 'three@example.com'),
		   (4, 'Ece', 'Elsewhere', '1990-01-01', 'tr', 'gold', 'Ankara',   '905321110004', 'four@example.com'),
		   (5, 'Efe', 'Long ago',  '1990-01-01', 'tr', 'gold', 'İstanbul', '905321110005', 'five@example.com'),
		   (6, 'Gül', 'No cart',   '1990-01-01', 'tr', 'gold', 'İstanbul', '905321110006', 'six@example.com')`,
		"insert into channel_consents (channel, address, allowed) select 'sms', phone, true from customers where id > 1 union all select 'email', email, true from customers where id > 1",
		`insert into customer_events (customer_id, type, category, amount_try, occurred_at) values
		   (2, 'cart_add', 'giyim', null, now() - interval '5 days'),
		   (3, 'cart_add', 'giyim', null, now() - interval '5 days'), (3, 'purchase', 'giyim', 100, now() - interval '4 days'),
		   (4, 'cart_add', 'giyim', null, now() - interval '5 days'),
		   (5, 'cart_add', 'giyim', null, now() - interval '45 days'),
		   (6, 'visit', null, null, now() - interval '5 days')`,
	} {
		if _, err := s.conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	api, _, _ := s.serve()
	s.work()
	do := func(method, path, body string, want int) map[string]any {
		t.Helper()
		status, answer := ask(t, method, api+path, body)
		if status != want {
			t.Fatalf("%s %s: status %d, %v", method, path, status, answer)
		}
		return answer
	}
	encoded, err := json.Marshal(map[string]string{"brief": brief})
	if err != nil {
		t.Fatal(err)
	}
	do("POST", "/api/campaigns", string(encoded), http.StatusCreated)
	read := do("POST", "/api/campaigns/1/audience", `{}`, http.StatusOK)
	if warnings, _ := read["warnings"].([]any); read["outcome"] != "ready" || len(warnings) != 0 {
		t.Errorf("the brief is %v, with the warnings %v and the rule\n%v", read["outcome"], warnings, read["rule"])
	}
	if offer, _ := read["offer"].(map[string]any); offer["discount"] != "%30 indirim" {
		t.Errorf("the offer is %v", offer)
	}
	for _, channel := range []string{"sms", "email"} {
		stream, err := http.Post(api+"/api/campaigns/1/content/"+channel+"/generate", "application/json", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		written, err := io.ReadAll(stream.Body)
		_ = stream.Body.Close()
		if err != nil || !strings.Contains(string(written), `"outcome":"ready"`) || !strings.Contains(string(written), "%30 indirim") {
			t.Fatalf("the text for %s: %s, %v", channel, written, err)
		}
	}
	review := do("POST", "/api/campaigns/1/review", `{}`, http.StatusCreated)
	if asked, _ := review["to_accept"].([]any); len(asked) != 0 {
		t.Errorf("the review asks to accept %v", asked)
	}
	do("POST", "/api/campaigns/1/approve", fmt.Sprintf(`{"review": %v}`, review["id"]), http.StatusOK)
	var ended map[string]any
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if ended = do("GET", "/api/campaigns/1", "", http.StatusOK); ended["status"] == "completed" {
			break
		}
	}
	var who string
	if err := s.conn.QueryRow(ctx, "select string_agg(channel || ' ' || customer_id || ' ' || state, ', ' order by channel) from deliveries").Scan(&who); err != nil {
		t.Fatal(err)
	}
	if ended["status"] != "completed" || who != "email 2 sent, sms 2 sent" {
		t.Errorf("the campaign is %v, and went to: %s; want customer 2 on both channels", ended["status"], who)
	}
}
