package campaign

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Counts says, for one channel, what became of the customers the rule
// selects.
//
// Of an approval that was given before, only Sending is known: the other
// numbers are those of a moment that is over, and nothing kept them. They
// are left out of the JSON then, and not written as zeros.
type Counts struct {
	// Matched is how many customers the rule selects.
	Matched int `json:"matched"`
	// NoAddress and NoConsent cannot be written to on this channel.
	NoAddress int `json:"no_address"`
	NoConsent int `json:"no_consent"`
	// Duplicate have an address that a customer with a lower id has too:
	// an address gets one message.
	Duplicate int `json:"duplicate"`
	// Sending is how many messages the approval wrote.
	Sending int `json:"sending"`
	// SendingOnly says that Sending is the one number that is known.
	SendingOnly bool `json:"-"`
}

// MarshalJSON leaves out the numbers that are not known.
func (c Counts) MarshalJSON() ([]byte, error) {
	if c.SendingOnly {
		return json.Marshal(struct {
			Sending int `json:"sending"`
		}{c.Sending})
	}
	type all Counts // the same fields, without this method
	return json.Marshal(all(c))
}

// reach returns, for one channel, who of the customers of an audience gets a
// message, and with which name.
//
// An address gets one message: of several customers with one address, the
// one with the lowest id stands for it. The first name is used when the
// customer has one and the address belongs to nobody else, in the whole
// table and not only in this audience: a message to a number that two
// people share must not greet one of them by name.
func reach(ctx context.Context, tx pgx.Tx, channel string, ids []int64) (Counts, []person, error) {
	counts := Counts{Matched: len(ids)}
	rows, err := tx.Query(ctx,
		`with holders as (
		     select case $1 when 'sms' then phone else email end as address, count(*) as n from customers group by 1
		 )
		 select r.customer_id, coalesce(r.address, ''), coalesce(r.unreachable_reason, ''), coalesce(c.first_name, ''), coalesce(h.n, 0)
		 from channel_reach r
		 join customers c on c.id = r.customer_id
		 left join holders h on h.address = r.address
		 where r.channel = $1 and r.customer_id = any($2)
		 order by r.customer_id`, channel, ids)
	if err != nil {
		return counts, nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var people []person
	for rows.Next() {
		var customer int64
		var address, reason, firstName string
		var holders int
		if err := rows.Scan(&customer, &address, &reason, &firstName, &holders); err != nil {
			return counts, nil, err
		}
		switch {
		case reason == "no_address":
			counts.NoAddress++
		case reason != "":
			counts.NoConsent++
		case seen[address]:
			counts.Duplicate++
		default:
			seen[address] = true
			name := ""
			if holders == 1 {
				name = strings.TrimSpace(firstName)
			}
			people = append(people, person{customer, address, name})
		}
	}
	counts.Sending = len(people)
	return counts, people, rows.Err()
}

// person is somebody who gets a message.
type person struct {
	customer int64
	address  string
	name     string // to greet with, and empty for the neutral word
}

func greetings(people []person) []string {
	names := make([]string, len(people))
	for i, p := range people {
		names[i] = p.name
	}
	return names
}

// namesNow returns the names a text of a draft would greet with if it went
// out now. A rule that cannot be run has nobody: whether it can is not a
// question about the text.
func namesNow(ctx context.Context, tx pgx.Tx, id int64, channel string, now time.Time) ([]string, error) {
	var rule []byte
	err := tx.QueryRow(ctx, "select s.rule from campaigns c join segment_versions s on s.id = c.current_segment_version_id where c.id = $1", id).Scan(&rule)
	if err != nil {
		return nil, fmt.Errorf("read the rule of campaign %d: %w", id, err)
	}
	if rule == nil {
		return nil, nil
	}
	var s segment.Segment
	if err := json.Unmarshal(rule, &s); err != nil {
		return nil, fmt.Errorf("the stored rule of campaign %d cannot be read: %w", id, err)
	}
	if _, problems := segment.Check(s); len(problems) > 0 {
		return nil, nil
	}
	ids, err := segment.Audience(ctx, tx, s, now)
	if err != nil {
		return nil, fmt.Errorf("work out the audience of campaign %d: %w", id, err)
	}
	_, people, err := reach(ctx, tx, channel, ids)
	if err != nil {
		return nil, fmt.Errorf("work out who of campaign %d can be reached by %s: %w", id, channel, err)
	}
	return greetings(people), nil
}
