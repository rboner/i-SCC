package audience

import (
	"slices"
	"testing"
)

// A last day, and an offer in words, stand in the brief with an ending behind
// them, and not in a longer word that only begins like them.
func TestWhatBeginsInABrief(t *testing.T) {
	for _, c := range []struct {
		brief, value string
		want         bool
	}{
		{"hediye kabı verelim", "hediye kap", true},
		{"hediye kablo verelim", "hediye kap", false},
		{"son gün 31 Aralığa kadar", "31 Aralık", true},
		{"20-31 Aralık arası indirim", "31 Aralık", true},
		{"20-31 Aralığa kadar indirim", "31 Aralık", true},
		{"131 Aralık arası indirim", "31 Aralık", false},
		{"31 Mart'a kadar indirim", "31 Mart", true},
		{"Mardin'deki müşterilere indirim", "Mart", false},
		{"Kasımpaşa'daki müşterilere indirim", "Kasım", false},
		{"kasımpatı hediye", "kasım", false},
		{"cumartesi günü indirim", "cuma", false},
		{"pazartesi günü indirim", "pazar", false},
		{"pazarlama indirimi", "pazar", false},
		{"pazarlanan ürünlerde indirim", "pazar", false},
		{"pazarlık payı", "pazar", false},
		{"pazarlığa son", "pazar", false},
		{"pazarcılara indirim", "pazar", false},
		{"pazaryerinde indirim", "pazar", false},
		{"salıncak indirimi", "salı", false},
		{"ocakbaşı indirimi", "ocak", false},
		{"aralıksız destek", "aralık", false},
		{"aralıklı indirim", "aralık", false},
		{"bu pazarki indirim", "pazar", true},
	} {
		if got := beginsIn(c.brief, c.value); got != c.want {
			t.Errorf("%q in %q: %t, want %t", c.value, c.brief, got, c.want)
		}
	}
}

func TestADashBelongsToACode(t *testing.T) {
	if standsAlone("kod KIS-20", "20") || standsAlone("kod KIS-20", "KIS") || !standsAlone("kod KIS-20", "KIS-20") {
		t.Error("\"KIS-20\" is one word")
	}
}

func TestAnAmountInLiraIsNoCode(t *testing.T) {
	if got := offers("İndirim kodu 100TRY değerinde"); slices.Contains(got, "100TRY") {
		t.Errorf("%q", got)
	}
}

// "Üzerinden" is no place and moves no bound, and "altı" in front of a month is
// a six. A number that the phrase does not say is told.
func TestWordsThatOnlyLookLikeABound(t *testing.T) {
	const site, since, half = "site üzerinden 3 kez alanlara", "alışverişinin üstünden 60 gün geçenlere", "40 yaş, altı aydır alışveriş yapmayanlara"
	for _, c := range []struct {
		phrase, days, count string
		told                bool
	}{
		{site, "null", "3", false}, {site, "null", "4", true},
		{since, "60", "null", false}, {since, "61", "null", true},
		{half, "180", "null", false}, {half, "41", "null", true},
	} {
		bought := `{"id":"c1","type":"event","event":"purchase","operator":"happened","within_days":` + c.days + `,"min_count":` + c.count + `,"category":null}`
		r, faults := check(written(t, "filtered", all(bought), p(c.phrase, "c1")), c.phrase)
		if told := slices.Contains(kinds(r.Warnings), AssumedNumber); len(faults) > 0 || told != c.told {
			t.Errorf("%q as %s days and %s times: %v, %v; want it told: %t", c.phrase, c.days, c.count, faults, r.Warnings, c.told)
		}
	}
}
