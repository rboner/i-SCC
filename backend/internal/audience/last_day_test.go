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
		{"hediye kocaman kutu verelim", "hediye koç", false},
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
	if standsAlone("kod KIS_20", "KIS") || standsAlone("kod KIS-20", "20") || standsAlone("kod KIS-20", "KIS") || !standsAlone("kod KIS-20", "KIS-20") {
		t.Error("\"KIS-20\" is one word")
	}
}

func TestAnAmountInLiraIsNoCode(t *testing.T) {
	if got := offers("İndirim kodu 100TRY değerinde"); slices.Contains(got, "100TRY") {
		t.Errorf("%q", got)
	}
}

// "Üzerinden" is no place and moves no bound. "Altı" behind an age is no six, and
// behind a comma it is one. A number that the phrase does not say is told.
func TestWordsThatOnlyLookLikeABound(t *testing.T) {
	const twice, weekly = "25 yaş altı, ayda iki kez alışveriş yapanlara", "31 yaş altı, haftada 2 kez alanlara"
	const site, since, half = "site üzerinden 3 kez alanlara", "alışverişinin üstünden 60 gün geçenlere", "40 yaş, altı aydır alışveriş yapmayanlara"
	for _, c := range []struct {
		phrase, days, count string
		told                bool
	}{
		{site, "null", "3", false}, {site, "null", "4", true},
		{since, "60", "null", false}, {since, "61", "null", true},
		{half, "180", "null", false}, {half, "41", "null", true},
		{"40 yaş. altı aydır alışveriş yapmayanlara", "180", "null", false}, {"40 yaş; altı aydır alışveriş yapmayanlara", "180", "null", false},
		{"40 yaş - altı aydır alışveriş yapmayanlara", "180", "null", false}, {"40 yaş (altı aydır alışveriş yapmayan)", "180", "null", false},
		{"40 yaş: altı aydır alışveriş yapmayanlara", "180", "null", false},
		{"son 6-ay içinde alanlara", "180", "null", false}, {"son 3 (üç) ay içinde alanlara", "90", "null", false},
		{"yirmi, beş gün", "25", "null", true}, {"yirmi beş gün", "25", "null", false},
		{twice, "30", "2", false}, {twice, "180", "2", true},
		{weekly, "7", "2", false}, {weekly, "42", "2", true},
	} {
		bought := `{"id":"c1","type":"event","event":"purchase","operator":"happened","within_days":` + c.days + `,"min_count":` + c.count + `,"category":null}`
		r, faults := check(written(t, "filtered", all(bought), p(c.phrase, "c1")), c.phrase)
		if told := slices.Contains(kinds(r.Warnings), AssumedNumber); len(faults) > 0 || told != c.told {
			t.Errorf("%q as %s days and %s times: %v, %v; want it told: %t", c.phrase, c.days, c.count, faults, r.Warnings, c.told)
		}
	}
}

func TestAnAgeInFrontOfAComma(t *testing.T) {
	const phrase = "31 yaş altı, haftada 2 kez alanlara"
	age := `{"id":"c1","type":"number","field":"age","operator":"at_most","value":30}`
	weekly := `{"id":"c2","type":"event","event":"purchase","operator":"happened","within_days":7,"min_count":2,"category":null}`
	if r, faults := check(written(t, "filtered", all(age, weekly), p(phrase, "c1", "c2")), phrase); len(faults) > 0 || len(r.Warnings) > 0 {
		t.Errorf("%v, %v; want no mistake and no warning", faults, r.Warnings)
	}
}

// What says who gets the message vouches for no offer: not an amount, not a day and
// not words.
func TestWhatTheAudienceHasIsNoOffer(t *testing.T) {
	for _, c := range []struct {
		who   string
		offer Offer
	}{
		{"en az 500 TL harcayan", Offer{Discount: "500 TL indirim"}},
		{"31 Aralık'a kadar üye olan", Offer{Ends: "31 Aralık"}},
		{"ücretsiz kargo kullanan", Offer{Discount: "ücretsiz kargo"}},
	} {
		a := written(t, "filtered", all(konya), p(c.who, "c1"), Phrase{Text: "indirim", Role: RoleOffer})
		a.Offer = c.offer
		if r, faults := check(a, c.who+" müşterilere indirim"); len(faults) > 0 || !slices.Contains(kinds(r.Warnings), OfferInvented) {
			t.Errorf("%q and %+v: %v, %v; want it told as made up", c.who, c.offer, faults, r.Warnings)
		}
	}
}

func TestAnAmountInsideALargerOne(t *testing.T) {
	const brief = "Konya'daki müşterilere 1.500 TL alışverişe indirim"
	a := written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "1.500 TL alışverişe indirim", Role: RoleOffer})
	a.Offer = Offer{Discount: "1.500 TL alışverişe 500 TL indirim"}
	if r, faults := check(a, brief); len(faults) > 0 || !slices.Contains(kinds(r.Warnings), OfferInvented) {
		t.Errorf("%v, %v; want the 500 TL told as made up", faults, r.Warnings)
	}
}

func TestHalfOfAWordWithADash(t *testing.T) {
	for _, c := range []struct {
		brief, phrase string
		want          []string
	}{
		{"İzmir-Bursa'daki müşterilere yazalım.", "İzmir", []string{"Bursa'daki"}},
		{"İzmir-Bursa'daki müşterilere yazalım.", "Bursa'daki", []string{"İzmir"}},
		{"İzmir-Bursa'daki müşterilere yazalım.", "İzmir-Bursa'daki", nil},
		{"Kod KIS-20 geçerli", "Kod KIS-20 geçerli", nil},
	} {
		if got := unused(c.brief, []string{c.phrase}); !slices.Equal(got, c.want) {
			t.Errorf("%q without %q: %q, want %q", c.brief, c.phrase, got, c.want)
		}
	}
}
