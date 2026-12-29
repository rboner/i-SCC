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

// What the database accepts in customers.phone and customers.email is what
// these functions return: digits only, and lower case without space around.
// The checks in the first migration hold that side; this test holds this one.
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
