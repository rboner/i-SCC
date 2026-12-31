package audience

import (
	"slices"
	"testing"
)

// "Son 3 aydaki" and "geçen haftaki" name a length of time as "son 3 ayda" does.
func TestALengthOfTimeWithKi(t *testing.T) {
	for word, want := range map[string]int64{
		"aydaki": 30, "ayki": 30, "aydakilere": 30, "aydakinden": 30,
		"haftadaki": 7, "haftaki": 7, "yıldaki": 365, "yılki": 365, "senedeki": 365, "seneki": 365,
		"aykırı": 0, "ayakkabı": 0, "yıldız": 0, "haftasonu": 0, "aydakika": 0,
	} {
		if days, ok := span(plain(word)); days != want || ok != (want > 0) {
			t.Errorf("%q: %d days, want %d", word, days, want)
		}
	}
	const phrase = "son 3 aydaki alışverişi olanlara"
	for days, told := range map[string]bool{"90": false, "30": true} {
		bought := `{"id":"c1","type":"event","event":"purchase","operator":"happened","within_days":` + days + `,"min_count":null,"category":null}`
		r, faults := check(written(t, "filtered", all(bought), p(phrase, "c1")), phrase)
		if len(faults) > 0 || slices.Contains(kinds(r.Warnings), AssumedNumber) != told {
			t.Errorf("%s days: %v, %v; want it told: %t", days, faults, r.Warnings, told)
		}
	}
}

// Behind "kod" a code is seen in small letters too, when it has a number.
func TestACodeInSmallLetters(t *testing.T) {
	for text, want := range map[string][]string{
		"%20 indirim, kod: yaz20":          {"%20", "yaz20"},
		"kodu Kis20 ile":                   {"Kis20"},
		"kod: 20yaz":                       {"20yaz"},
		"indirim kodu kış-20":              {"kış-20"},
		"yaz20 koleksiyonu":                nil, // nothing says that it is a code
		"kodu gönderelim":                  nil,
		"kod yok, 20 gün":                  nil,
		"indirim kodu 100tl değerinde":     {"100 TL"},
		"indirim kuponu 2xl bedenlerde":    nil,
		"kodu sms ile, kodu 3 gün geçerli": nil,
	} {
		if got := offers(text); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	const brief = "Konya'daki müşterilere %20 indirim, kod: yaz20"
	for code, told := range map[string]bool{"": true, "yaz20": false, "YAZ20": false} {
		a := written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "%20 indirim, kod: yaz20", Role: RoleOffer})
		a.Offer = Offer{Discount: "%20 indirim", Code: code}
		r, faults := check(a, brief)
		if len(faults) > 0 || slices.Contains(kinds(r.Warnings), OfferMissing) != told || slices.Contains(kinds(r.Warnings), OfferInvented) {
			t.Errorf("code %q: %v, %v; want it missed: %t", code, faults, r.Warnings, told)
		}
	}
}

// Words that the brief does not have are told also when a number stands next to
// them that it has. A word with another ending is the same word.
func TestWordsThatTheOfferAdds(t *testing.T) {
	for _, c := range []struct{ brief, discount, told string }{
		{"%20 indirim", "%20 indirim ve ücretsiz kargo", "ücretsiz kargo"},
		{"%20 indirim, ücretsiz kargo", "%20 indirim ve ücretsiz kargo", ""},
		{"%20 indirim verelim, kargo da ücretsiz olsun", "%20 indirim, ücretsiz kargo", ""},
		{"kış indirimini duyuralım: tüm montlarda %20 indirim", "tüm montlarda %20 indirim", ""},
		{"montlarda %20 indirim", "montlar için %20 indirimli", ""},
		{"hediye kitabı ve %10 indirim", "hediye kitap ve %10 indirim", ""},
		{"%20 indirim, kod KIS20", "KIS20 koduyla %20 indirim", ""},
		{"500 TL indirim", "500 lira indirim", ""},
		{"500 TL indirim", "500 lira indirim ve hediye çeki", "hediye çeki"},
		{"%20 indirim", "%20 indirim ve hediye çantası", "hediye çantası"},
		{"1.000 TL alışverişe 100 TL indirim", "1.000 TL'ye 100 TL'lik indirim", ""},
		{"%20'lik indirim", "yüzde 20’lik indirim", ""},
		{"3 al 2 öde, %10 indirim", "%10 indirim ve 3 al 2 öde", ""},
		{"%10 indirim", "%10 indirim ve 3 al 2 öde", "al öde"},
		{"3 al 2 öde, %10 indirim", "%10 indirim ve alışveriş çeki", "alışveriş çeki"},
		{"%10 indirim, kod KIS", "%10 indirim, kod YAZ", "YAZ"},
		{"Bursa'ya özel %10 indirim", "Bursa’ya özel %10 indirim", ""},
	} {
		a := written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: c.brief, Role: RoleOffer})
		a.Offer = Offer{Discount: c.discount}
		r, faults := check(a, "Konya'daki müşterilere "+c.brief)
		var told string
		for _, w := range r.Warnings {
			if w.Kind == OfferInvented {
				told += w.Value
			}
		}
		if len(faults) > 0 || told != c.told {
			t.Errorf("%q from %q: %v, told %q, want %q", c.discount, c.brief, faults, told, c.told)
		}
	}
}

// What the audience is called vouches for no word of the offer.
func TestWordsOfTheAudienceAreNoOffer(t *testing.T) {
	const who = "ücretsiz kargo kullanan"
	a := written(t, "filtered", all(konya), p(who, "c1"), Phrase{Text: "%20 indirim", Role: RoleOffer})
	a.Offer = Offer{Discount: "%20 indirim ve ücretsiz kargo"}
	if r, faults := check(a, who+" müşterilere %20 indirim"); len(faults) > 0 || !slices.Contains(kinds(r.Warnings), OfferInvented) {
		t.Errorf("%v, %v; want the free shipping told as made up", faults, r.Warnings)
	}
}
