// Package address turns an e-mail address or a phone number into the one form
// in which the database stores it. Customers, consent rows and deliveries all
// hold that form, so that two spellings of one address are one address.
package address

import (
	"strings"
	"unicode"
)

// Email returns the normal form of an e-mail address: without the space around
// it and in lower case. ok is false when the result cannot be an address: it
// is empty, has space inside, or does not have exactly one "@" with text on
// both sides.
func Email(raw string) (normal string, ok bool) {
	normal = strings.ToLower(strings.TrimSpace(raw))
	// Any kind of space, also the no-break space that copied text can carry.
	if strings.ContainsFunc(normal, unicode.IsSpace) {
		return "", false
	}
	local, domain, found := strings.Cut(normal, "@")
	if !found || local == "" || domain == "" || strings.Contains(domain, "@") {
		return "", false
	}
	return normal, true
}

// Phone returns the normal form of a phone number: digits only, starting with
// the country code. A Turkish mobile number written without its country code
// gets it: "0532 123 45 67" and "532 123 45 67" both become "905321234567".
// Any other number has to come with its country code and is kept as it is;
// only for Turkey is a 0 between the country code and the number removed.
// ok is false when what is left is not a number of a plausible length.
//
// The normal form has no "+", so one thing is lost: a foreign number of
// exactly ten digits that starts with 5 would be read as a Turkish mobile
// number if it were normalised a second time. The customers are Turkish.
func Phone(raw string) (normal string, ok bool) {
	var digits strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	normal = digits.String()

	// "+" and "00" both say that a country code follows.
	international := strings.HasPrefix(strings.TrimSpace(raw), "+") || strings.HasPrefix(normal, "00")
	normal = strings.TrimPrefix(normal, "00")
	if !international {
		switch {
		case len(normal) == 11 && strings.HasPrefix(normal, "05"):
			normal = "90" + normal[1:]
		case len(normal) == 10 && strings.HasPrefix(normal, "5"):
			normal = "90" + normal
		}
	}
	// "+90 (0532) 123 45 67": the country code and, after it, the 0 that is
	// only dialled inside the country. No Turkish number has a 0 there, so
	// it goes. Left in, one phone would be stored as two addresses.
	if strings.HasPrefix(normal, "900") {
		normal = "90" + normal[3:]
	}
	// No country code starts with 0. With its country code a number has at
	// most 15 digits, and none that could receive a message has fewer than 8.
	if len(normal) < 8 || len(normal) > 15 || strings.HasPrefix(normal, "0") {
		return "", false
	}
	return normal, true
}
