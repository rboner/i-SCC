package audience

import (
	"slices"
	"strings"
	"testing"
	"unicode"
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
		"%20 indirim, kod: yaz20":                         {"%20", "yaz20"},
		"kodu Kis20 ile":                                  {"Kis20"},
		"kod: 20yaz":                                      {"20yaz"},
		"indirim kodu kış-20":                             {"kış-20"},
		"yaz20 koleksiyonu":                               nil, // nothing says that it is a code
		"kodu gönderelim":                                 nil,
		"kod yok, 20 gün":                                 nil,
		"indirim kodu 100tl değerinde":                    {"100 TL"},
		"indirim kuponu 2xl bedenlerde":                   nil,
		"kodu sms ile, kodu 3 gün geçerli":                nil,
		"kod: i\u0307lk20":                                {"ilk20"},
		"kodu 100liralık alışverişlerde":                  {"100 TL"},
		"kodu 3gün geçerli":                               nil,
		"kodu 5yıldızlı otellerde":                        nil,
		"Kod: A50 ile %20 indirim":                        {"%20", "A50"},
		"kodu A4 kâğıda basalım":                          nil,
		"A50 modellerinde %20 indirim":                    {"%20"},
		"KIS20 koduyla A50 modellerinde %20 indirim":      {"%20", "KIS20"},
		"KIS20 koduyla indirim, A50 modellerinde geçerli": {"KIS20"},
		"indirim kuponu A50 modellerinde geçerli":         nil,
		"indirim kuponu yaz20":                            {"yaz20"},
		"kodu indirim için, iphone15 modellerinde":        nil,
		"kod: KIS_20":                                     {"KIS_20"},
		"kod: _KIS20_":                                    {"KIS20"},
		"indirim kuponu 50liralık":                        {"50 TL"},
		"kupon %20lik indirim":                            {"%20"},
		"KIS20 koduyla iPhone15 modellerinde %20 indirim": {"%20", "KIS20"},
		"Kodu 3GÜN geçerli":                               nil,
		"Kod 30GÜN geçerli":                               nil,
		"KODU 3GUN GEÇERLİ":                               nil,
		"Kodu 2HAFTA geçerli":                             nil,
		"KODU 5KİŞİYE GÖNDERELİM":                         nil,
		"KODU 3GÜNDE BİTİYOR":                             nil,
		"Kodu 24SAATTEN önce kullanın":                    nil,
		"Kodu 30GÜNLÜK":                                   nil,
		"kodu 24saat geçerli":                             nil,
		"Kodu 24SAAT geçerli":                             nil,
		"kodu 3kez kullanılabilir":                        nil,
		"kodu 24saatliğine açtık":                         nil,
		"kodu 3kezliğine kullanın":                        nil,
		"kodunuzla YAZLIK alın":                           {"YAZLIK"},
		"kodu 5kişiye gönderelim":                         nil,
		"kod: 20YIL":                                      {"20YIL"}, // the colon says that it is the code
		"kodunuz: 24SAAT":                                 {"24SAAT"},
		"kod : 7gun":                                      {"7gun"},
		"kod: 7gün":                                       {"7gün"},
		"Not: kodu 3GÜN geçerli":                          nil,
		"kod:KIS20, saat 10:30":                           {"KIS20"},
		"kodu: SMS ile":                                   nil,
		"SEPET10 KODU İLE %10 İNDİRİM":                    {"%10", "SEPET10"},
		"KIS20 koduyla TÜM ürünlerde":                     {"KIS20"},
		"kod 20AYRICALIK":                                 {"20AYRICALIK"}, // begins like "20 ay"
		"kod 3GÜNEŞ":                                      {"3GÜNEŞ"},
		"indirim kodunuz yaz20":                           {"yaz20"},
		"kodun yaz20":                                     {"yaz20"},
		"kodum: yaz20":                                    {"yaz20"},
		"kuponumuz yaz20":                                 {"yaz20"},
		"kuponunuz: yaz20":                                {"yaz20"},
		"kuponumuz YAZLIK":                                {"YAZLIK"},
		"kodunuz a50":                                     {"a50"},
		"kuponunuz a50 modellerinde geçerli":              nil,
		"kodunuz 3gün geçerli":                            nil,
		"indirim kodunu yaz20 olarak duyuralım":           {"yaz20"},
		"indirim kodunuzu yaz20 olarak duyuralım":         {"yaz20"},
		"3gün kodunuz yaz20":                              {"yaz20"},
		// The code stood in front of the word, so what follows is none.
		"KIS20 kodunu iphone15 alanlara gönderelim":           {"KIS20"},
		"KIS20 kodunuz iphone15 modellerinde geçerli":         {"KIS20"},
		"KIS20 indirim kodunuz iphone15 modellerinde geçerli": {"KIS20"},
		"KIS20 geçerli. Kodunuz yaz20":                        {"KIS20", "yaz20"},
		"KIS20. Kodunuz YAZLIK":                               {"KIS20", "YAZLIK"},
		"KIS20 kodunuz: YAZLIK":                               {"KIS20", "YAZLIK"},
		"Kupon: %20lik indirim":                               {"%20"},
		"İndirim kuponu: 50liralık":                           {"50 TL"},
		"Not: YAZLIK ürünlerde %20":                           {"%20"},
		"kod: 20lik":                                          nil,
		"KIS20 kupon kodunuz iphone15 modellerinde geçerli":   {"KIS20"},
		"KIS20 geldi, indirim kodunuz yaz20":                  {"KIS20", "yaz20"},
		"KIS20 kodu A50 modellerinde geçerli":                 {"KIS20"},
		"bu kupon koduyla iphone15 modellerinde %20 indirim":  {"%20"},
		"iPhone15 kodu yaz20":                                 {"yaz20"},
		"KIS20 ve kodunuz yaz20":                              {"KIS20", "yaz20"},
		"kuponumuz kupon20 ile":                               {"kupon20"},
		"şu kodla: YAZLIK":                                    {"YAZLIK"},
		// A count, a channel, an amount or a percentage with an ending, also in capitals.
		"KODU 24SAATLİĞİNE AÇTIK":             nil,
		"KODU 3KEZLİĞİNE KULLANIN":            nil,
		"KODU 3GÜNDÜR GEÇERLİ":                nil,
		"KODU 5KİŞİYLE PAYLAŞIN":              nil,
		"KODU 24SAATİN SONUNA KADAR KULLANIN": nil,
		"KODU 3GÜNLERDE KULLANIN":             nil,
		"kodu E-POSTAYLA gönderelim":          nil,
		"KODU EPOSTADAN GÖNDERELİM":           nil,
		"KODU SMSLE GÖNDERELİM":               nil,
		"KODU 100LİRALIK ALIŞVERİŞTE":         {"100 TL"},
		"KODU 100TLYE KADAR":                  {"100 TL"},
		"KUPON %20LİK İNDİRİM":                {"%20"},
		"kod 20AYDIN":                         {"20AYDIN"},
		"kod 20GÜNDEM":                        {"20GÜNDEM"},
		"kod EMAIL20":                         {"EMAIL20"},
		// The colon is the one behind "kod", and a new line leaves it where it is.
		"Kod:\n20YIL":                   {"20YIL"},
		"Kodla indirim: 24SAAT geçerli": nil,
		"İndirim kodla: 20YIL":          {"20YIL"},
		// An amount with any word behind it is no code, as a count is none.
		"Kod: 20LIKE":                             {"20LIKE"}, // "20lik" and an ending would be "20liğe"
		"Kod 20LUKE":                              {"20LUKE"},
		"KUPON 20LİKTE GEÇERLİ":                   nil,
		"kod: 20LİK":                              nil,
		"kuponu 20likte geçerli":                  nil,
		"kodu 10ayse20 olarak duyuralım":          {"10ayse20"}, // begins like "10 ay", and ends in a number
		"kuponun 100lirası bizden":                {"100 TL"},
		"KUPONUN 100LİRASI BİZDEN":                {"100 TL"},
		"KUPONUN 100LİRASINI BİZ ÖDÜYORUZ":        {"100 TL"},
		"KUPONUN 100TLSİNDEN SONRASI":             {"100 TL"},
		"kuponu 100tlüzeri alışverişte":           {"100 TL"},
		"kodu 20likpaketlerde geçerli":            nil,
		"kod: 100tlindirim":                       {"100 TL", "100tlindirim"}, // the colon says that it is the code
		"kodunuz: 100lirası bizden":               {"100 TL"},
		"kod 20AYSU":                              {"20AYSU"},
		"(KIS20) koduyla TÜM ürünlerde":           {"KIS20"},
		"PS5 (kodunuz YAZLIK)":                    {"PS5", "YAZLIK"},
		"PS5 (kodunuz YAZLIK, kişi başı 1 kupon)": {"PS5", "YAZLIK"},
		"PS5 (kodunuz YAZKUPON)":                  {"PS5", "YAZKUPON"},
		"KIS20 (indirim koduyla) TÜM ürünlerde":   {"KIS20"},
		"KIS20 (kodla) TÜM ürünlerde":             {"KIS20"},
		"KIS20 (kuponunuz) TÜM ürünlerde":         {"KIS20"},
		"KIS20 (kupon kodunuz) TÜM ürünlerde":     {"KIS20"},
		"PS5 [kodunuz YAZLIK]":                    {"PS5", "YAZLIK"},
		"PS5 – kodunuz yaz20":                     {"PS5", "yaz20"},
		"PS5 — kodunuz YAZLIK":                    {"PS5", "YAZLIK"},
		"PS5 - kodunuz YAZLIK":                    {"PS5", "YAZLIK"},
		"PS5 -kodunuz YAZLIK":                     {"PS5", "YAZLIK"},
		"PS5- kodunuz YAZLIK":                     {"PS5", "YAZLIK"},
		"KIS-20 kodunuz iphone15 alanlara":        {"KIS-20"},
		"kod: -yaz20-":                            {"yaz20"},
		"KIS20 (indirim kodu) TÜM ürünlerde":      {"KIS20"},
		"KIS20 [KODUNUZ] TÜM ürünlerde":           {"KIS20"},
		"İndirim kodu (kupon) YAZLIK":             {"YAZLIK"},
		"kodunuz (YAZLIK) TÜM ürünlerde":          {"YAZLIK"},
		"PS5 | kodunuz YAZLIK":                    {"PS5", "YAZLIK"},
		"PS5 / kodunuz YAZLIK":                    {"PS5", "YAZLIK"},
		"PS5 • kodunuz YAZLIK":                    {"PS5", "YAZLIK"},
		"PS5… kodunuz YAZLIK":                     {"PS5", "YAZLIK"},
		"PS5 👉 kodunuz YAZLIK":                    {"PS5", "YAZLIK"},
		"PS5 * kodunuz YAZLIK":                    {"PS5", "YAZLIK"},
		"PS5 ❤️ kodunuz YAZLIK":                   {"PS5", "YAZLIK"},
		"“KIS20” kodunuz iphone15 modellerinde":   {"KIS20"},
		"KIS20' kodunuz iphone15 modellerinde":    {"KIS20"},
		"kod: 👉 20YIL":                            {"20YIL"},
		"KODU 24SAATLIGINE ACTIK":                 nil,
		"kod: (20YIL)":                            {"20YIL"}, // a bracket leaves the colon where it is
		"kod: - 20YIL":                            {"20YIL"},
		// Missed: "PS5" has the form of a code, so the one behind the word is not looked for. A colon helps.
		"PS5 kodu yaz20":  {"PS5"},
		"PS5 kodu: yaz20": {"PS5", "yaz20"},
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
		{"%10 indirim", "%10 indirim ve 3 al 2 öde", "3 al 2 öde"},
		{"3 al 2 öde, %10 indirim", "%10 indirim ve 5 al 1 öde", "5 1"},
		{"üç al iki öde, %10 indirim", "%10 indirim ve 3 al 2 öde", ""},
		{"%20 indirim ve 3 taksit", "%20 indirim ve 12 taksit", "12"},
		{"yirmi günde %20 indirim", "20 günde %20 indirim", ""},
		{"1.000 TL'ye 100 TL indirim", "1000 liraya 100 lira indirim", ""},
		{"3 al 2 öde, %10 indirim", "%10 indirim ve alışveriş çeki", "alışveriş çeki"},
		{"%10 indirim, kod KIS", "%10 indirim, kod YAZ", "YAZ"},
		{"%20 i\u0307ndirim", "%20 i\u0307ndirim", ""},
		{"%20 indirim", "%20 indirim ve 'hediye'", "hediye"},
		{"%20 indirim", "%20 indirim ve “hediye”", "hediye"},
		{"500₺'lik indirim", "500₺'lik indirim", ""},
		{"Bursa'da %10 indirim", "Bursada %10 indirim", ""},
		{"500 TL'ye varan indirim", "500 liraya varan indirim", ""},
		{"montlarda %20 indirim", "montlara %20 indirim", ""},
		{"kitap ve %10 indirim", "kitabı ve %10 indirim", ""},
		{"ücretli kargo, %20 indirim", "%20 indirim, ücretsiz kargo", "ücretsiz"},
		{"kargo ücreti yok, %20 indirim", "%20 indirim, ücretsiz kargo", "ücretsiz"},
		{"tüm ürünlerimizde %20 indirim", "tüm ürünlerde %20 indirim", ""},
		{"montlarda %20 indirim", "mont için %20 indirim", ""},
		{"çaylarda %20 indirim", "çay için %20 indirim", ""},
		{"kargo için ücret alınır, %20 indirim", "%20 indirim, ücretsiz kargo", "ücretsiz"},
		{"hediye çeki, %20 indirim", "%20 indirim, hediye çekiliş", "çekiliş"},
		{"çanak ve %10 indirim", "%10 indirim ve çanta", "çanta"},
		{"çay ve %10 indirim", "%10 indirim ve çanta", "çanta"},
		{"Bursa'ya özel %10 indirim", "Bursa’ya özel %10 indirim", ""},
		// A number in words, on either side and of two words.
		{"3 al 2 öde, %10 indirim", "%10 indirim ve üç al iki öde", ""},
		{"3 al 2 öde, %10 indirim", "%10 indirim ve beş al iki öde", "beş"},
		{"%20 indirim ve on iki taksit", "%20 indirim ve 12 taksit", ""},
		{"%20 indirim ve 12 taksit", "%20 indirim ve on iki taksit", ""},
		{"%20 indirim ve on iki taksit", "%20 indirim ve 2 taksit", "2"},
		{"%20 indirim ve 2 taksit", "%20 indirim ve on iki taksit", "on iki"},
		{"%20 indirim ve on iki taksit", "%20 indirim ve on iki taksit", ""},
		{"%20 indirim ve yüz beş puan", "%20 indirim ve 105 puan", ""},
		{"%20 indirim ve on iki taksit", "%20 indirim ve iki taksit", "iki"},
		{"yüzde yirmi indirim ve 100 TL hediye çeki", "yüzde yirmi beş indirim ve 100 TL hediye çeki", "yirmi beş"},
		{"%20 indirim ve yirmi beş puan", "%20 indirim ve yirmi üç puan", "yirmi üç"},
		{"%20 indirim ve yirmi beş puan", "%20 indirim ve yirmilik paket", "yirmilik paket"},
		{"%20 indirim ve yüz yirmi beş puan", "%20 indirim ve 125 puan", ""},
		{"%20 indirim ve yüz yirmi beş puan", "%20 indirim ve 25 puan", "25"},
		{"%20 indirim ve yüz elli puan", "%20 indirim ve 150 puan", ""},
		{"%20 indirim ve iki yüz puan", "%20 indirim ve 200 puan", ""},
		{"%20 indirim ve iki yüz elli puan", "%20 indirim ve iki yüz puan", "iki yüz"},
		{"yüze özel krem ve %20 indirim", "bir yüz kremi ve %20 indirim", ""},
		{"yirmi yüz kremi, %10 indirim", "20 yüz kremi, %10 indirim", ""},
		{"on yirmi kişiye %20 indirim", "20 kişiye %20 indirim", ""},
		// A mark between two numbers keeps them apart.
		{"%10 indirim: el, yüz, iki al bir öde", "%10 indirim: el, yüz, 2 al 1 öde", ""},
		{"üç ürüne yirmi, beş ürüne elli puan, %10 indirim", "%10 indirim, 3 ürüne 20, 5 ürüne 50 puan", ""},
		{"%20 indirim", "%20 indirim, on ve beş", "on, beş"},
		{"%20 indirim, hediye ve puan", "%20 indirim, on hediye ve beş yüz puan", "on, beş yüz"},
		{"ilk yirmi 500 TL altı siparişe %10 indirim", "%10 indirim, 500 TL altı ilk 20 siparişe", ""},
		{"puan yüz %10 yirmi gün geçerli", "100 puan, %10, 20 gün geçerli", ""},
		{"yeni bir tat ve %20 indirim", "%20 indirim ve tatil", "tatil"},
		{"ikinci ürün yarı fiyatına, %20 indirim", "%20 indirim ve yarış bileti", "yarış bileti"},
		{"ikiz arabası ve %20 indirim", "iki arabası ve %20 indirim", "iki"},
		// Words for a number that are other words as well.
		{"1.000 TL altına %10, üstüne %20 indirim", "1.000 TL altı %10, üstü %20 indirim", ""},
		{"yüze özel bakım ürünlerinde %20 indirim", "yüz bakım ürünlerinde %20 indirim", ""},
		{"%10 indirim ve 1.500 puan hediye", "%10 indirim ve 1500 puan hediye", ""},
		{"%10 indirim ve 1.500 puan hediye", "%10 indirim ve 500 puan hediye", "500"},
		{"%10 indirim: 1.500 puan, 2.500 puan.", "%10 indirim: 1500 puan, 2500 puan.", ""},
		{"%20 indirim, 10.01.2027'ye kadar", "%20 indirim, 10.01'e kadar", ""},
		{"3 ürün seçip sepete ekleyene %20 indirim", "3 ürün seç, %20 indirim", ""},
		{"3 üründe 2 öder, %10 indirim", "%10 indirim ve 3 üründe 2 öde", ""},
		// Four letters in common, and no ending behind them.
		{"montlarda %20 indirim", "%20 indirim ve montaj", "montaj"},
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

// A count right behind "kod" is no code, in small letters and in capitals, and is
// one behind a colon.
func TestACountIsNoCode(t *testing.T) {
	for _, count := range strings.Fields("3gün 3hafta 3ay 3yıl 3sene 3saat 3dakika 3kez 3defa 3kişi 3adet") {
		for _, c := range []string{count, strings.ToUpperSpecial(unicode.TurkishCase, count)} {
			if got := offers("kodu " + c + " geçerli"); len(got) != 0 {
				t.Errorf("kodu %s: %q, want no code", c, got)
			}
			if got := offers("kod: " + c); !slices.Equal(got, []string{c}) && len(c) > len("3ay") {
				t.Errorf("kod: %s: %q, want it", c, got)
			}
		}
	}
}
