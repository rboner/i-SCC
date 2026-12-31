package catalog

import "testing"

func TestResolve(t *testing.T) {
	cases := []struct {
		field, text, value string
		ok                 bool
	}{
		{City, "İstanbul", "İstanbul", true},
		// Another case, and without the Turkish letters.
		{City, "istanbul", "İstanbul", true},
		{City, "ISTANBUL", "İstanbul", true},
		{City, "Istanbul", "İstanbul", true},
		{City, " eskisehir ", "Eskişehir", true},
		// The i without a dot, as a Turkish keyboard writes ISTANBUL in lower case.
		{City, "ıstanbul", "İstanbul", true},
		{City, "KAYSERİ", "Kayseri", true},
		{City, "izmir", "İzmir", true},
		// A letter written as a plain letter and a mark of its own: what lower
		// case makes of "İstanbul" in some programs, and the same for "ş".
		{City, "i\u0307stanbul", "İstanbul", true},
		{City, "I\u0307stanbul", "İstanbul", true},
		{City, "Eskis\u0327ehir", "Eskişehir", true},
		{City, "Antep", "Gaziantep", true},
		{Category, "Ev  ve   Yaşam", "ev ve yaşam", true},
		{Category, "ev & yasam", "ev ve yaşam", true},
		{Category, "teknoloji", "elektronik", true},
		{LoyaltyTier, "Altın", "gold", true},
		{LoyaltyTier, "GOLD", "gold", true},
		{Language, "Türkçe", "tr", true},
		{Language, "ingilizce", "en", true},
		{Language, "turkce", "tr", true},
		{LoyaltyTier, "gumus", "silver", true},
		{LoyaltyTier, "PLATİN", "platinum", true},
		// Close to a value is not a value.
		{City, "İstanbul'da", "", false},
		{City, "Trabzon", "", false},
		{City, "", "", false},
		// A label that is not a tier: the model has to report it, not map it.
		{LoyaltyTier, "sadık müşteri", "", false},
		{LoyaltyTier, "VIP", "", false},
		// A value of another field.
		{City, "gold", "", false},
		{"age", "30", "", false},
	}
	for _, c := range cases {
		value, ok := Resolve(c.field, c.text)
		if value != c.value || ok != c.ok {
			t.Errorf("Resolve(%q, %q) = %q, %v; want %q, %v", c.field, c.text, value, ok, c.value, c.ok)
		}
	}
}

// Every Turkish letter has a row here, also those that no name of the
// catalogue has yet.
func TestFold(t *testing.T) {
	if got, want := fold("  ĞÜŞİÖÇ \t ğüşıöç  Â â I i "), "gusioc gusioc a a i i"; got != want {
		t.Errorf("fold gave %q, want %q", got, want)
	}
}

// Two values of one field must not share a spelling: Resolve would then
// return whichever comes first.
func TestNoSpellingNamesTwoValues(t *testing.T) {
	for _, field := range Fields() {
		seen := map[string]string{}
		for _, value := range Values(field) {
			for _, name := range append([]string{value}, Synonyms(field, value)...) {
				key := fold(name)
				if other, taken := seen[key]; taken && other != value {
					t.Errorf("%s: %q names both %q and %q", field, name, other, value)
				}
				seen[key] = value
			}
		}
	}
}

// A synonym for a value that does not exist would never be found by anyone.
func TestEverySynonymBelongsToAValue(t *testing.T) {
	for field, byValue := range synonyms {
		if Values(field) == nil {
			t.Errorf("synonyms has the field %q, which has no values", field)
		}
		for value := range byValue {
			if got, ok := Resolve(field, value); !ok || got != value {
				t.Errorf("synonyms of %s has %q, which is not a value of that field", field, value)
			}
		}
	}
}
