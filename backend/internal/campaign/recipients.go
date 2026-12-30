package campaign

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/rboner/i-SCC/backend/internal/delivery"
)

// Neutral is what stands for the first name when there is none to use: the
// customer has none, or the address is one that several customers have.
const Neutral = "Değerli müşterimiz"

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

// reach returns, for one channel, the recipients among the customers of an
// audience, each with the text as that customer gets it.
//
// An address gets one message: of several customers with one address, the
// one with the lowest id stands for it. The first name is used when the
// customer has one and the address belongs to nobody else, in the whole
// table and not only in this audience: a message to a number that two
// people share must not greet one of them by name.
func reach(ctx context.Context, tx pgx.Tx, channel string, ids []int64, t text) (Counts, []delivery.Recipient, error) {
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
	var recipients []delivery.Recipient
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
			recipients = append(recipients, t.to(customer, channel, address, greeting(firstName, holders)))
		}
	}
	counts.Sending = len(recipients)
	return counts, recipients, rows.Err()
}

// greeting is the name a message uses for a customer.
func greeting(firstName string, holders int) string {
	if name := strings.TrimSpace(firstName); name != "" && holders == 1 {
		return name
	}
	return Neutral
}

// to is the message of one customer: the text with the name in its place.
func (t text) to(customer int64, channel, address, name string) delivery.Recipient {
	return delivery.Recipient{
		CustomerID: customer,
		Channel:    channel,
		Address:    address,
		Subject:    strings.ReplaceAll(t.subject, FirstName, name),
		Body:       strings.ReplaceAll(t.body, FirstName, name),
	}
}
