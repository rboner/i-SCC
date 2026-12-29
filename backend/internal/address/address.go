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
// A number of another country has to say so with a "+" or "00" in front and
// is then kept as it is; only for Turkey is a 0 between the country code and
// the number removed.
//
// ok is false when raw is not one number and nothing else. Between the digits
// only what people write there is passed over: space, dashes, ".", "/",
// brackets and the direction marks that copied text carries, and one "+"
// before the first digit. A word, an extension or a digit of another script
// makes the whole input wrong; dropping it would store a different number.
// ok is also false when the length is not plausible, which for a Turkish
// number means exactly twelve digits, and when a number without "+" or "00"
// is not a Turkish one: a mobile number with a digit missing, or a landline
// without its 0, would otherwise be kept as a number of another country.
//
// The normal form has no "+". So Phone is for what a person wrote, not for a
// value that is stored already: a stored number of another country is
// refused when it is passed again, and one of exactly ten digits that starts
// with 5 would come back as a Turkish mobile number. The customers are
// Turkish and are reached on mobile numbers.
func Phone(raw string) (normal string, ok bool) {
	plus := false
	var digits strings.Builder
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case unicode.IsSpace(r), strings.ContainsRune("./()", r), unicode.Is(unicode.Pd, r), unicode.Is(unicode.Cf, r):
		case r == '+' && !plus && digits.Len() == 0:
			// "+90 ..." and also "(+90) ...".
			plus = true
		default:
			return "", false
		}
	}
	normal = digits.String()

	// "+" and "00" both say that a country code follows.
	zeros := strings.HasPrefix(normal, "00")
	international := plus || zeros
	normal = strings.TrimPrefix(normal, "00")
	// "00532 123 45 67" is a Turkish mobile number with one 0 too many. That
	// is far more likely than a number of the country with the code 53,
	// which can be written with a "+".
	if zeros && !plus && len(normal) == 10 && strings.HasPrefix(normal, "5") {
		return "", false
	}
	if !international {
		switch {
		case len(normal) == 11 && strings.HasPrefix(normal, "05"):
			normal = "90" + normal[1:]
		case len(normal) == 10 && strings.HasPrefix(normal, "5"):
			normal = "90" + normal
		case strings.HasPrefix(normal, "90"):
			// Written with the country code and without the "+".
		default:
			// Nothing says that a country code comes first, so this is a
			// Turkish number with a digit missing or one too many, or a
			// landline. Kept as it is, it would be a number of another
			// country.
			return "", false
		}
	}
	// "+90 (0532) 123 45 67": the country code and, after it, the 0 that is
	// only dialled inside the country. No Turkish number has a 0 there, so
	// it goes. Left in, one phone would be stored as two addresses.
	if strings.HasPrefix(normal, "900") {
		normal = "90" + normal[3:]
	}
	// No other country code starts with 90, and every Turkish number has ten
	// digits after it, the first of which is not 0. A digit too few or too
	// many is a typing mistake, and so is a second 0 after the country code:
	// with a digit missing elsewhere the length would be right.
	if strings.HasPrefix(normal, "90") && (len(normal) != 12 || normal[2] == '0') {
		return "", false
	}
	// No country code starts with 0. With its country code a number has at
	// most 15 digits, and none that could receive a message has fewer than 8.
	if len(normal) < 8 || len(normal) > 15 || strings.HasPrefix(normal, "0") {
		return "", false
	}
	return normal, true
}
