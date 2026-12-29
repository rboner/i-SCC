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
		{"+90 0532 123 45 67", "905321234567", true},
		{"0090 0532 123 45 67", "905321234567", true},
		{"90 0532 123 45 67", "905321234567", true},
		{"0532 123 45 67", "905321234567", true},
		{"(532) 123-45-67", "905321234567", true},
		{"5321234567", "905321234567", true},
		// A number with another country code stays as it is, also when it has
		// ten digits like a Turkish number without its country code.
		{"+44 20 7946 0958", "442079460958", true},
		{"+47 12 34 56 78", "4712345678", true},
		{"4712345678", "4712345678", true},
		// Only the "+" says that this is not a Turkish mobile number written
		// without its country code.
		{"+53 5123 4567", "5351234567", true},
		{"53 5123 4567", "905351234567", true},
		// What people write between the digits.
		{"0532-123-45-67", "905321234567", true},
		{"0532.123.45.67", "905321234567", true},
		{"0532/123 45 67", "905321234567", true},
		{"0532\u00a0123\u00a045\u00a067", "905321234567", true},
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
		{"0532 123 45 6", "", false},
		// Something else than the number. Dropping it would store a different
		// number.
		{"+90 532 123 45 67 dahili 12", "", false},
		{"+90 532 123 45 6\u0667", "", false},
		{"0532 123 45 67 x12", "", false},
		{"+90 532 +123 45 67", "", false},
		{"0532 123 45 67\xff", "", false},
		// Ten digits without "+" that do not start with 5 are taken as a number
		// with its country code. A Turkish landline typed without its 0 looks
		// like that; the comment of Phone says why it is kept.
		{"212 123 45 67", "2121234567", true},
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
// side has to hold on its own.
func TestNormalFormsAreStable(t *testing.T) {
	for _, raw := range []string{"+90 532 123 45 67", "0532 123 45 67", "+44 20 7946 0958"} {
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
