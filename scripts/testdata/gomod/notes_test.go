package notes

import (
	"errors"
	"testing"
)

func TestValidateAcceptsATitle(t *testing.T) {
	if err := Validate("buy milk"); err != nil {
		t.Fatalf("got error %v, want nil", err)
	}
}

func TestValidateRejectsBlankTitle(t *testing.T) {
	for _, title := range []string{"", "   ", "\t\n"} {
		err := Validate(title)
		var invalid *ValidationError
		if !errors.As(err, &invalid) {
			t.Fatalf("Validate(%q) = %v, want a *ValidationError", title, err)
		}
		if invalid.Field != "title" {
			t.Fatalf("Validate(%q) names field %q, want %q", title, invalid.Field, "title")
		}
	}
}

func TestCountWords(t *testing.T) {
	got := CountWords([]string{"buy oat milk", "call", ""})
	want := map[string]int{"buy oat milk": 3, "call": 1, "": 0}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for title, n := range want {
		if got[title] != n {
			t.Fatalf("CountWords counted %d words in %q, want %d", got[title], title, n)
		}
	}
}
