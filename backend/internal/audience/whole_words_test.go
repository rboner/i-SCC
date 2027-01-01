package audience

import (
	"slices"
	"strings"
	"testing"
)

// A phrase that ends inside a word can say the opposite of what the brief says.
// The rest of the word is told, as the words are that nothing uses.
func TestAPhraseCutInsideAWordIsTold(t *testing.T) {
	const brief = "Konya'daki, son 20 günde alışveriş yapmayanlara %20 indirim yazalım."
	did := strings.Replace(bought, `"min_count":3`, `"min_count":null`, 1)
	for quote, want := range map[string][]string{
		"son 20 günde alışveriş yapmayanlara": nil,
		"son 20 günde alışveriş yapmayan":     {"yapmayanlara"},
		"son 20 günde alışveriş yap":          {"yapmayanlara"},
		"on 20 günde alışveriş yapmayanlara":  {"son"},
	} {
		a := written(t, "filtered", all(konya, did), p("Konya", "c1"), p(quote, "c3"), Phrase{Text: "%20 indirim", Role: RoleOffer})
		a.Offer = Offer{Discount: "%20 indirim"}
		r, faults := check(a, brief)
		var got []string
		for _, w := range r.Warnings {
			if w.Kind == UnusedText {
				got = append(got, w.Value)
			}
		}
		if len(faults) > 0 || !slices.Equal(got, want) {
			t.Errorf("%q: %v, %q is told, want %q", quote, faults, got, want)
		}
	}
	for _, c := range []struct {
		brief, phrase string
		want          []string
	}{
		{"Konyaaltı'ndaki üyelere", "Konya", []string{"Konyaaltı'ndaki"}},
		{"Konya'daki üyelere", "Konya", nil},
		{"Konya'daki üyelere", "'daki", []string{"Konya'daki"}},
		{"'gold' üyelere", "gold", nil},
		{"'gold' indirimi", "indirimi", []string{"'gold'"}},
		{"yeni ' sezon", "", []string{"yeni ' sezon"}}, // a mark that stands alone is no word
		{"%20 indirim", "20 indirim", nil},
		{"%20'lik indirim", "%2", []string{"%20'lik indirim"}},
		{"1.500 TL harcayanlara", "500 TL harcayanlara", []string{"1"}},
	} {
		if got := unused(c.brief, []string{c.phrase}); !slices.Equal(got, c.want) {
			t.Errorf("%q of %q: %q is told, want %q", c.phrase, c.brief, got, c.want)
		}
	}
}
