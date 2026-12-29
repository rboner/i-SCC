package address_test

import (
	"testing"

	"github.com/rboner/i-SCC/backend/internal/address"
)

func TestEmail(t *testing.T) {
	cases := []struct {
		raw    string
		normal string
		ok     bool
	}{
		{"ayse@example.com", "ayse@example.com", true},
		{"  Ayse.Yilmaz@Example.COM \n", "ayse.yilmaz@example.com", true},
		{"AYSE@EXAMPLE.COM", "ayse@example.com", true},
		{"", "", false},
		{"   ", "", false},
		{"ayse.example.com", "", false},
		{"@example.com", "", false},
		{"ayse@", "", false},
		{"ayse@@example.com", "", false},
		{"ayse yilmaz@example.com", "", false},
		{"ayse\u00a0yilmaz@example.com", "", false},
		{"ayse\tyilmaz@example.com", "", false},
		// A character that cannot be seen, and bytes that are not text.
		{"ayse\x00yilmaz@example.com", "", false},
		{"ayse\u200byilmaz@example.com", "", false},
		{"ayse\x07@example.com", "", false},
		{"ayse\xff@example.com", "", false},
		// A sign that only looks like "@".
		{"ayse\uff20example.com", "", false},
	}
	for _, c := range cases {
		normal, ok := address.Email(c.raw)
		if normal != c.normal || ok != c.ok {
			t.Errorf("Email(%q) = %q, %v; want %q, %v", c.raw, normal, ok, c.normal, c.ok)
		}
	}
}

func TestPhone(t *testing.T) {
	cases := []struct {
		raw    string
		normal string
		ok     bool
	}{
		// One Turkish number in the forms people write it.
		{"+90 532 123 45 67", "905321234567", true},
		{"905321234567", "905321234567", true},
		{"0090 532 123 45 67", "905321234567", true},
		// With the country code and the 0 that is only dialled inside the country.
		{"+90 (0532) 123 45 67", "905321234567", true},
		{"(+90) 532 123 45 67", "905321234567", true},
		{"+90 0532 123 45 67", "905321234567", true},
		{"0090 0532 123 45 67", "905321234567", true},
		{"90 0532 123 45 67", "905321234567", true},
		{"0532 123 45 67", "905321234567", true},
		{"(532) 123-45-67", "905321234567", true},
		{"5321234567", "905321234567", true},
		// A number with another country code stays as it is, also when it has
		// ten digits like a Turkish number without its country code. It has to
		// come with a "+": without it nothing says that it is one, and "00"
		// is taken for Turkey's own code only.
		{"+44 20 7946 0958", "442079460958", true},
		{"0044 20 7946 0958", "", false},
		{"0051 1 234 5678", "", false},
		{"+47 12 34 56 78", "4712345678", true},
		{"4712345678", "", false},
		{"12345678", "", false},
		// Only the "+" says that this is not a Turkish mobile number written
		// without its country code.
		{"+53 5123 4567", "5351234567", true},
		{"53 5123 4567", "905351234567", true},
		// With "00" such a number is refused: it looks like a Turkish mobile
		// number with one 0 too many, and that is the likelier of the two.
		{"00532 123 45 67", "", false},
		{"0053 5123 4567", "", false},
		{"00532 123 45 6", "", false},
		{"00532 123 45 678", "", false},
		// No country code starts with 0, also not after a "+".
		{"+00532 123 45 67", "", false},
		{"+0090 532 123 45 67", "", false},
		{"+0532 123 45 67", "", false},
		// What people write between the digits.
		{"0532-123-45-67", "905321234567", true},
		{"0532.123.45.67", "905321234567", true},
		{"0532/123 45 67", "905321234567", true},
		{"0532\u00a0123\u00a045\u00a067", "905321234567", true},
		{"0532 123\u201345\u201367", "905321234567", true},
		// Copied from a contact, with the marks for the direction of the text.
		{"\u202a+90 532 123 45 67\u202c", "905321234567", true},
		// The shortest and the longest number.
		{"+1234567", "", false},
		{"+12345678", "12345678", true},
		{"+123456789012345", "123456789012345", true},
		{"+1234567890123456", "", false},
		// A Turkish number with a digit missing or one too many, and with two
		// zeros after the country code.
		{"+90 532 123 45", "", false},
		{"+90 532 123 45 678", "", false},
		{"+90 00532 123 45 67", "", false},
		// Two zeros and a digit missing: twelve digits, and still no number.
		{"+90 00532 123 45 6", "", false},
		{"+90 0032 123 45 67", "", false},
		{"0532 123 45 6", "", false},
		// Something else than the number. Dropping it would store a different
		// number.
		{"+90 532 123 45 67 dahili 12", "", false},
		{"+90 532 123 45 6\u0667", "", false},
		{"0532 123 45 67 x12", "", false},
		{"+90 532 +123 45 67", "", false},
		{"++90 532 123 45 67", "", false},
		{"532 123 45 67+", "", false},
		{"0532 123 45 67\xff", "", false},
		// Without "+" or "00" only a Turkish number is one: a mobile number
		// without its 0 and with a digit missing or one too many, and a
		// landline without its 0, are not kept as numbers of another country.
		{"532 123 45 6", "", false},
		{"532 123 45 678", "", false},
		{"212 123 45 67", "", false},
		{"", "", false},
		{"no digits", "", false},
		{"12345", "", false},
		{"1234567890123456", "", false},
		// A national number that is not a mobile one has no country code to add.
		{"0212 123 45 67", "", false},
	}
	for _, c := range cases {
		normal, ok := address.Phone(c.raw)
		if normal != c.normal || ok != c.ok {
			t.Errorf("Phone(%q) = %q, %v; want %q, %v", c.raw, normal, ok, c.normal, c.ok)
		}
	}
}

// A normal form stays as it is when it is normalised again. The database
// stores what these functions return and checks only its shape, so this
// side has to hold on its own. For a phone number it holds for Turkish
// numbers; one of another country is refused without its "+".
func TestNormalFormsAreStable(t *testing.T) {
	foreign, ok := address.Phone("+44 20 7946 0958")
	if !ok {
		t.Fatal("Phone(+44 20 7946 0958) is not ok")
	}
	if again, ok := address.Phone(foreign); ok {
		t.Errorf("Phone(%q) = %q, true; without its + a number of another country has to be refused", foreign, again)
	}
	for _, raw := range []string{"+90 532 123 45 67", "0532 123 45 67"} {
		once, ok := address.Phone(raw)
		if !ok {
			t.Fatalf("Phone(%q) is not ok", raw)
		}
		if twice, ok := address.Phone(once); !ok || twice != once {
			t.Errorf("Phone(%q) = %q, %v; a normal form has to stay as it is", once, twice, ok)
		}
	}
	once, _ := address.Email("  Ayse@Example.com ")
	if twice, ok := address.Email(once); !ok || twice != once {
		t.Errorf("Email(%q) = %q, %v; a normal form has to stay as it is", once, twice, ok)
	}
}
