// Package address turns an e-mail address or a phone number into the one form
// in which the database stores it. Customers, consent rows and deliveries all
// hold that form, so that two spellings of one address are one address.
package address

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Email returns the normal form of an e-mail address: without the space around
// it and in lower case. ok is false when the result cannot be an address: it
// is empty, is not valid UTF-8, has space or a character that cannot be seen
// inside, or does not have exactly one "@" with text on both sides.
func Email(raw string) (normal string, ok bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	normal = strings.ToLower(strings.TrimSpace(raw))
	if strings.ContainsFunc(normal, unseen) {
		return "", false
	}
	local, domain, found := strings.Cut(normal, "@")
	if !found || local == "" || domain == "" || strings.Contains(domain, "@") {
		return "", false
	}
	return normal, true
}

// unseen reports a character that a reader of an address does not see as part
// of it: any kind of space, also the no-break space that copied text can
// carry; a control character such as NUL, which PostgreSQL does not store;
// and a format character such as the zero-width space. With one of them two
// addresses that look the same would be two addresses.
func unseen(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

// Phone returns the normal form of a phone number: digits only, starting with
// the country code. A Turkish mobile number written without its country code
// gets it: "0532 123 45 67" and "532 123 45 67" both become "905321234567".
// Any other number has to come with its country code and is kept as it is;
// only for Turkey is a 0 between the country code and the number removed.
//
// ok is false when raw is not a number and nothing else. Between the digits
// only what people write there is passed over: space, "-", ".", "/" and
// brackets, and one "+" at the start. A word, an extension or a digit of
// another script makes the whole input wrong; dropping it would store a
// different number. ok is also false when what is left does not have a
// plausible length, which for a Turkish number is exactly twelve digits.
//
// The normal form has no "+", so two things are lost. A foreign number of
// exactly ten digits that starts with 5 would be read as a Turkish mobile
// number if it were normalised a second time. And ten digits without "+"
// that do not start with 5 are taken as a number with its country code, so a
// Turkish landline typed without its 0 is kept as a foreign number. The
// customers are Turkish and are reached on mobile numbers.
func Phone(raw string) (normal string, ok bool) {
	raw = strings.TrimSpace(raw)
	rest, plus := strings.CutPrefix(raw, "+")
	var digits strings.Builder
	for _, r := range rest {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case unicode.IsSpace(r), strings.ContainsRune("-./()", r):
		default:
			return "", false
		}
	}
	normal = digits.String()

	// "+" and "00" both say that a country code follows.
	international := plus || strings.HasPrefix(normal, "00")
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
	// No other country code starts with 90, and every Turkish number has ten
	// digits after it. A digit too few or too many is a typing mistake, and
	// a second 0 after the country code is one as well.
	if strings.HasPrefix(normal, "90") && len(normal) != 12 {
		return "", false
	}
	// No country code starts with 0. With its country code a number has at
	// most 15 digits, and none that could receive a message has fewer than 8.
	if len(normal) < 8 || len(normal) > 15 || strings.HasPrefix(normal, "0") {
		return "", false
	}
	return normal, true
}
