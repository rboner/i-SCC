package audience

import (
	"slices"
	"strings"
	"testing"
)

// A phrase that ends inside a word can say the opposite of what the brief says,
// and the rest of the word is the only trace of it.
func TestAPhraseStandsInWholeWords(t *testing.T) {
	const brief = "Konya'daki, son 20 günde alışveriş yapmayanlara %20 indirim yazalım."
	for quote, whole := range map[string]bool{
		"son 20 günde alışveriş yapmayanlara": true,
		"son 20 günde alışveriş yapmayan":     false,
		"son 20 günde alışveriş yap":          false,
		"on 20 günde alışveriş yapmayanlara":  false,
		"0 günde alışveriş yapmayanlara":      false,
	} {
		_, faults := check(written(t, "filtered", all(konya, bought), p("Konya", "c1"), p(quote, "c3")), brief)
		if got := slices.ContainsFunc(faults, func(f Fault) bool { return f.Code == notInBrief }); got == whole {
			t.Errorf("%q: %v, want it taken: %t", quote, faults, whole)
		}
	}
	text := spell("Konyaaltı'nda ya da Konya'da, %20'den fazla")
	for quote, at := range map[string]int{"Konya": 20, "Konyaaltı": 0, "%20": 30, "20": 31, "Konya'da": 20, "'da": 25, "altı": -1, "2": -1} {
		if got := text.quoted(spell(quote), 0); got != at {
			t.Errorf("%q stands at %d, want %d", quote, got, at)
		}
	}
	// The word that is taken is the one that is quoted, and not a part of another.
	if got := unused("goldenler ve gold üyeler", []string{"gold üyeler", "gold"}); !slices.Equal(got, []string{"goldenler"}) {
		t.Errorf("not used: %q", got)
	}
}

// The model is asked once more, and told that words are quoted whole. When it cuts
// the word again there is no audience.
func TestAPhraseCutInsideAWordIsAskedForOnceMore(t *testing.T) {
	const brief = "Konya'daki, son 20 günde alışveriş yapmayanlara yazalım."
	quoted := func(quote string) answer {
		return written(t, "filtered", all(konya, strings.Replace(bought, `"min_count":3`, `"min_count":null`, 1)), p("Konya'daki", "c1"), p(quote, "c3"))
	}
	result, _, asked, err := understand(t, brief, text(t, quoted("son 20 günde alışveriş yap")), text(t, quoted("son 20 günde alışveriş yapma")))
	if err != nil || result.Outcome != Unusable {
		t.Errorf("%s, %v; want it unusable", result.Outcome, err)
	}
	if !strings.Contains(asked.asked[1].User, "in whole words") {
		t.Errorf("the second question does not say what was wrong: %s", asked.asked[1].User)
	}
}
