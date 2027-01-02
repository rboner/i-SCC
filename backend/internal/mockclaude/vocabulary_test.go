package mockclaude_test

import (
	"context"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/llm"
	"github.com/rboner/i-SCC/backend/internal/mockclaude"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// day0 is any day: two rules are compared by what they say.
var day0 = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func read(t *testing.T, brief string) (audience.Result, int, error) {
	t.Helper()
	server := httptest.NewServer(mockclaude.Handler(mockclaude.Marketing))
	defer server.Close()
	claude, err := llm.New("test-key", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	result, err := audience.Understand(context.Background(), claude, audience.DefaultConfig(), brief, func(audience.Call) { calls++ })
	return result, calls, err
}

// Two groups with "ya da" between them are more people than the two together
// are. The mock joins with "all" only, so it asks.
func TestTheMockAsksAboutAnOr(t *testing.T) {
	for brief, want := range map[string][]string{
		"Konya'daki ya da gold üyelere yazalım.":                              {"gold üyelere"},
		"Son 10 günde siteye girenlere veya 30 yaş üstü müşterilere":          {"30 yaş üstü müşterilere"},
		"Konya'daki ya da gold üyelere veya 30 yaş üstü müşterilere yazalım.": {"gold üyelere", "30 yaş üstü müşterilere"},
		// The "or" between marks, at the start of a sentence, behind an offer, and with a word more.
		"Konya'daki müşterilere, ya da gold üyelere yazalım.":                                  {"gold üyelere"},
		"Konya'da olan ya da gold üyelere yazalım.":                                            {"olan", "gold üyelere"},
		"Gold üyelere ya da Bursa'daki 30 yaş üstü müşterilere yazalım.":                       {"Bursa'daki", "30 yaş üstü müşterilere"},
		"Konya'daki müşterilere ya da, gold üyelere yazalım.":                                  {"gold üyelere"},
		"Konya'daki müşterilere yazalım. Ya da gold üyelere yazalım.":                          {"gold üyelere"},
		"Konya'daki müşterilere %10 indirim ya da gold üyelere kargo bedava":                   {"gold üyelere"},
		"Konya'daki müşterilere veya sadece gold üyelere yazalım.":                             {"gold üyelere"},
		"Konya'daki müşterilere (veya gold üyelere) yazalım.":                                  {"gold üyelere"},
		"Konya'daki müşterilere yada gold üyelere %10 indirim.":                                {"gold üyelere"},
		"Konya'daki müşterilere veyahut gold üyelere yazalım.":                                 {"gold üyelere"},
		"Konya'daki müşterilere yahut gold üyelere yazalım.":                                   {"gold üyelere"},
		"Konya'daki müşterilere ve ya gold üyelere yazalım.":                                   {"gold üyelere"},
		"Gold üyelere ya da son 6 ay içinde alışveriş yapan müşterilere %10 indirim.":          {"alışveriş yapan müşterilere"},
		"Gold üyelere veya bugüne kadar 5.000 TL'den fazla harcayan müşterilere kargo bedava.": {"5.000 TL'den fazla harcayan müşterilere"},
		"Konya'daki müşterilere veya 500 TL üzeri alışveriş yapan müşterilere %10 indirim.":    {"alışveriş yapan müşterilere"},
		"Konya'daki müşterilere veya 1.500 TL üzeri alışveriş yapan müşterilere %10 indirim.":  {"alışveriş yapan müşterilere"},
		"Gold üyelere ya da Kasım'da alışveriş yapan müşterilere teşekkür edelim.":             {"alışveriş yapan müşterilere"},
		"Platin ya da en azından gold üyelere haber verelim.":                                  {"gold üyelere"},
		"Gold üyelere ya da bütün müşterilere yazalım.":                                        {"bütün müşterilere"},
		"Gold üyelere veya herkese yazalım.":                                                   {"herkese"},
		"Bütün müşterilere ya da sadece gold üyelere yazalım.":                                 {"gold üyelere"},
	} {
		result, _, err := read(t, brief)
		var open []string
		for _, p := range audience.Open(result.Reading.Phrases, result.Reading.Segment) {
			open = append(open, p.Text)
			if p.Role != audience.RoleAudience {
				t.Errorf("%q: %q has the role %s, and is about the audience", brief, p.Text, p.Role)
			}
		}
		if err != nil || result.Outcome != audience.NeedsDecision || !slices.Equal(open, want) {
			t.Errorf("%q: %s, open: %q, %v; want %q", brief, result.Outcome, open, err, want)
		}
	}
}

// An "or" about something else joins the two groups as before.
func TestAnOrAboutSomethingElse(t *testing.T) {
	for _, brief := range []string{
		"Konya'daki gold üyelere SMS ya da e-posta ile %10 indirim",
		"Konya'daki müşterilere çay ya da kahve ikram edelim, gold üyelere özel olsun.",
		"Çay ya da kahve. Konya'daki gold üyelere yazalım.",
		"Konya'daki müşterilere dünyada ilk kez gold üyelere özel indirim",
		"Hedef kitle: Gold üyeler\nHediye: kupa ya da termos\nKayseri'dekiler hariç",
		"Hedef: Konya'daki müşteriler\nKanal: SMS ya da WhatsApp\nGold üyelere özel olsun",
	} {
		result, _, err := read(t, brief)
		if rule := result.Reading.Segment.Rule; err != nil || result.Outcome != audience.Ready || rule == nil || len(rule.Conditions) != 2 {
			t.Errorf("%q: %s, %+v, %v; want two conditions", brief, result.Outcome, result.Reading.Phrases, err)
		}
	}
}

// What the mock knows, each through the real client and all the checks. The
// README lists these words.
func TestTheVocabulary(t *testing.T) {
	day := func(n int) *int { return &n }
	age, spend, more := int64(30), int64(5000), int64(9000)
	for brief, want := range map[string][]segment.Condition{
		"Bursa'daki gold üyelerimize yazalım.": {
			{Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"Bursa"}},
			{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.In, Values: []string{"gold"}}},
		"Bursa'daki gold üyelikler için": {
			{Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"Bursa"}},
			{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.In, Values: []string{"gold"}}},
		"Konya ve Adana'da yaşayan müşterilere": {{Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"Konya", "Adana"}}},
		"Kayseri'dekiler hariç, gümüş ya da platin üyelere": {
			{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}},
			{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.In, Values: []string{"silver", "platinum"}}},
		"Son 14 günde sepetini doldurup almayan müşterilere": {{Type: segment.CartAbandoned, WithinDays: day(14)}},
		"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.": {
			{Type: segment.CartAbandoned, WithinDays: day(30)},
			{Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"İstanbul"}}},
		"Son 7 günde sepete ekleyip satın almayan üyelere":  {{Type: segment.CartAbandoned, WithinDays: day(7)}},
		"Son 2 haftada en az 3 kez alışveriş yapanlara":     {{Type: segment.Event, Event: segment.Purchase, Operator: segment.Happened, WithinDays: day(14), MinCount: day(3)}},
		"Son 3 ayda hiç alışveriş yapmayan müşterilere":     {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(90)}},
		"Gümüş yada altın üyelere":                          {{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.In, Values: []string{"silver", "gold"}}},
		"Son 90 günde hiç bir ürün satın almayan üyelere":   {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(90)}},
		"Son 90 günde hiçbirşey satın almayan üyelere":      {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(90)}},
		"Son 90 günde hiçbir alışveriş yapmayan üyelere":    {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(90)}},
		"Son 90 günde hiçbir şey satın almayan müşterilere": {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(90)}},
		"Son 10 günde siteye girenlere":                     {{Type: segment.Event, Event: segment.Visit, Operator: segment.Happened, WithinDays: day(10)}},
		"30 yaşın altındaki müşterilere":                    {{Type: segment.Number, Field: segment.Age, Operator: segment.LessThan, Value: &age}},
		"30 yaş altı üyelere":                               {{Type: segment.Number, Field: segment.Age, Operator: segment.LessThan, Value: &age}},
		"Son 10 günde en az 3 kez siteye girenlere":         {{Type: segment.Event, Event: segment.Visit, Operator: segment.Happened, WithinDays: day(10), MinCount: day(3)}},
		"Son 10 günde siteye en az 3 kez girenlere":         {{Type: segment.Event, Event: segment.Visit, Operator: segment.Happened, WithinDays: day(10), MinCount: day(3)}},
		"Son 60 günde hiç siteye girmeyen müşterilere":      {{Type: segment.Event, Event: segment.Visit, Operator: segment.NotHappened, WithinDays: day(60)}},
		"Bursa haricinde":                                {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Bursa"}}},
		"Kayseri'dekiler hariçtir":                       {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Gold olmayanlara":                               {{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.NotIn, Values: []string{"gold"}}},
		"Kayseri'dekiler HARİÇ":                          {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Kayseri DIŞINDAKİ müşterilere":                  {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Kayseri dışındaki müşterilere":                  {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Gold olmayan üyelere":                           {{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.NotIn, Values: []string{"gold"}}},
		"Konya'da olmayan müşterilere":                   {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Konya"}}},
		"Kayseri'dekiler Hariç":                          {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Son 30 günde alışveriş yapMAYAN müşterilere":    {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(30)}},
		"Son 30 günde satın alma yapanlara":              {{Type: segment.Event, Event: segment.Purchase, Operator: segment.Happened, WithinDays: day(30)}},
		"Son 30 günde satın almamış müşterilere":         {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(30)}},
		"istanbul'daki müşterilere":                      {{Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"İstanbul"}}},
		"SON 30 GÜNDE ALIŞVERİŞ YAPMAYAN MÜŞTERİLERE":    {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(30)}},
		"son 30 gunde alisveris yapmayan musterilere":    {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(30)}},
		"Son  30 günde  alışveriş  yapmayan müşterilere": {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(30)}},
		"gumus uyelere":                                  {{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.In, Values: []string{"silver"}}},
		"bursadaki, konyadaki ve Adanalı müşterilere":    {{Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"Bursa", "Konya", "Adana"}}},
		"30 yaş üstü müşterilere":                        {{Type: segment.Number, Field: segment.Age, Operator: segment.AtLeast, Value: &age}},
		"En fazla 30 yaşında olan müşterilere":           {{Type: segment.Number, Field: segment.Age, Operator: segment.AtMost, Value: &age}},
		"30 yaşın üzerindeki müşterilere":                {{Type: segment.Number, Field: segment.Age, Operator: segment.MoreThan, Value: &age}},
		"30 yaşın üstündeki müşterilere":                 {{Type: segment.Number, Field: segment.Age, Operator: segment.MoreThan, Value: &age}},
		"30 yaş ve üzeri müşterilere":                    {{Type: segment.Number, Field: segment.Age, Operator: segment.AtLeast, Value: &age}},
		"5.000 TL'den fazla, 9.000 TL'den az harcayan müşterilere": {
			{Type: segment.Number, Field: segment.LifetimeSpend, Operator: segment.MoreThan, Value: &spend},
			{Type: segment.Number, Field: segment.LifetimeSpend, Operator: segment.LessThan, Value: &more}},
		"30 yaşından büyüklere":                      {{Type: segment.Number, Field: segment.Age, Operator: segment.MoreThan, Value: &age}},
		"30 yaşından küçüklere":                      {{Type: segment.Number, Field: segment.Age, Operator: segment.LessThan, Value: &age}},
		"30 yaşından küçük olan müşterilere":         {{Type: segment.Number, Field: segment.Age, Operator: segment.LessThan, Value: &age}},
		"30 yaşından büyük müşterilere":              {{Type: segment.Number, Field: segment.Age, Operator: segment.MoreThan, Value: &age}},
		"5.000 TL'den fazla harcayan müşterilere":    {{Type: segment.Number, Field: segment.LifetimeSpend, Operator: segment.MoreThan, Value: &spend}},
		"Toplam 5.000 TL'den az harcayanlara":        {{Type: segment.Number, Field: segment.LifetimeSpend, Operator: segment.LessThan, Value: &spend}},
		"Toplam en az 5.000 TL harcamış müşterilere": {{Type: segment.Number, Field: segment.LifetimeSpend, Operator: segment.AtLeast, Value: &spend}},
		"Toplam en az 5.000 TL harcaYANLARA":         {{Type: segment.Number, Field: segment.LifetimeSpend, Operator: segment.AtLeast, Value: &spend}},
		"Son 30 günde alışveriş yapmış müşterilere":  {{Type: segment.Event, Event: segment.Purchase, Operator: segment.Happened, WithinDays: day(30)}},
		"Toplam en az 5.000 TL harcayan müşterilere": {{Type: segment.Number, Field: segment.LifetimeSpend, Operator: segment.AtLeast, Value: &spend}},
	} {
		result, _, err := read(t, brief)
		if err != nil || result.Outcome != audience.Ready || result.Reading.Segment.Rule == nil {
			t.Errorf("%q: %s, %q, %+v, %v", brief, result.Outcome, result.Problems, result.Reading.Phrases, err)
			continue
		}
		got := slices.Clone(result.Reading.Segment.Rule.Conditions)
		for i := range got {
			got[i].ID = ""
		}
		a, b := segment.Segment{Scope: "filtered", Rule: &segment.Rule{Match: "all", Conditions: got}}, segment.Segment{Scope: "filtered", Rule: &segment.Rule{Match: "all", Conditions: want}}
		if segment.Sentence(a, day0) != segment.Sentence(b, day0) || len(result.Reading.Warnings) != 0 {
			t.Errorf("%q was read as\n%s\nwith %v, want\n%s", brief, segment.Sentence(a, day0), result.Reading.Warnings, segment.Sentence(b, day0))
		}
	}
}

func TestWhatTheMockDoesNotKnow(t *testing.T) {
	if result, _, err := read(t, "Gold üyelere %10 indirim, kod  SES10."); err != nil || result.Reading.Offer.Code != "SES10" {
		t.Errorf("a code behind two spaces: %+v, %v", result.Reading.Offer, err)
	}
	// An amount with kuruş is taken whole.
	if result, _, err := read(t, "Konya'daki müşterilere 12,50 TL indirim"); err != nil || result.Reading.Offer.Discount != "12,50 TL indirim" || len(result.Reading.Warnings) != 0 {
		t.Errorf("an offer with kuruş: %+v, %+v, %v", result.Reading.Offer, result.Reading.Warnings, err)
	}
	// Somebody it does not know is unsupported, next to what it knows.
	result, _, err := read(t, "İzmir'deki podcast dinleyen müşterilere %10 indirim, kod SES10.")
	open := audience.Open(result.Reading.Phrases, result.Reading.Segment)
	if err != nil || result.Outcome != audience.NeedsDecision || len(open) != 1 || open[0].Text != "podcast dinleyen müşterilere" || open[0].Verdict != audience.Unsupported {
		t.Errorf("a phrase it does not know: %+v, %v", result, err)
	}
	if o := result.Reading.Offer; o.Discount != "%10 indirim" || o.Code != "SES10" {
		t.Errorf("the offer: %+v", o)
	}
	// "Hiç" without a window, everyone, and nobody.
	for brief, want := range map[string]audience.Outcome{
		// Turned around, and with kuruş. Read as what they look like, these
		// would be for the other people, and for nearly everybody.
		"5.000 TL'den fazla harcamayan müşterilere":                     audience.NeedsDecision,
		"5.000 TL'den az harcamayan müşterilere":                        audience.NeedsDecision,
		"En az 5.000 TL harcamayan müşterilere":                         audience.NeedsDecision,
		"30 yaşından küçük olmayan müşterilere":                         audience.NeedsDecision,
		"30 yaş üstü olmayan üyelere":                                   audience.NeedsDecision,
		"1.500,50 TL'den fazla harcayan müşterilere":                    audience.NeedsDecision,
		"Hiç alışveriş yapmayan müşterilere":                            audience.NeedsDecision,
		"İzmir'deki podcast dinleyenlere %10 indirim":                   audience.NeedsDecision,
		"Podcast dinleyen gold üyelere":                                 audience.NeedsDecision,
		"Podcast dinleyen bütün müşterilere":                            audience.NeedsDecision,
		"Geçen yaz tatile çıkmış olan İzmir'deki müşterilere":           audience.NeedsDecision,
		"Gold üyelere KDV hariç 500 TL indirim":                         audience.Ready,
		"Bu kez bütün müşteriler değil, gold üyelere":                   audience.Ready,
		"Gold üyelere %20 indirim, indirimli ürünler hariç":             audience.Ready,
		"Son 14 günde sepetinde ayakkabı bırakan müşterilere":           audience.NeedsDecision,
		"Bütün müşterilerimize %20 indirim.":                            audience.Ready,
		"Son 30 günde sepetine ürün ekleyip yorum yapmayan müşterilere": audience.NeedsDecision,
		"Yeni sezon geldi, samimi bir dille anlatalım":                  audience.NoAudience,
		"Altınordu'daki müşterilere":                                    audience.NeedsDecision,
		// Neither of these is a cart that was left: the first asks for people
		// who bought nothing at all, the others for people without a cart.
		"Son 30 günde sepetine ürün ekleyip hiç alışveriş yapmayan müşterilere": audience.NeedsDecision,
		"Son 30 günde sepetine ürün eklemeyen ve alışveriş yapmayan üyelere":    audience.NeedsDecision,
		"Son 30 günde sepetinde ürün olmayan ve satın almayan üyelere":          audience.NeedsDecision,
		"Müşterileri yeniden alışveriş yapmaya çağıralım":                       audience.NeedsDecision,
		"Son 30 günde sepete ekleyip hiçbir ürün almayan müşterilere":           audience.NeedsDecision,
		"Son 30 günde sepetine ürün ekleyip hiçbir şey satın almayan üyelere":   audience.NeedsDecision,
		// Two words that say "no" are the first group again.
		"Gold olmayanlar hariç müşterilere yazalım.":    audience.NeedsDecision,
		"Gold olmayan üyeler hariç herkese yazalım.":    audience.NeedsDecision,
		"Konya'da olmayanlar hariç herkese %10 indirim": audience.NeedsDecision,
		"Konya'da olmayanlar dışındaki müşterilere":     audience.NeedsDecision,
		// The "no" is further away, in front, or about more than its phrase.
		"Bütün müşterilere %10 indirim, gold üyeler dahil değil.":                audience.NeedsDecision,
		"Bursa'dakiler ve gold üyeler hariç herkese %10 indirim.":                audience.NeedsDecision,
		"30 yaş altı gold üyeler hariç herkese %10 indirim.":                     audience.NeedsDecision,
		"30 yaş ve üzeri gold üyeler hariç herkese %10 indirim.":                 audience.NeedsDecision,
		"Bursalı gold üyeler hariç herkese %10 indirim.":                         audience.NeedsDecision,
		"Bursa'ya gold üyeler hariç, kargo bedava":                               audience.Ready,
		"Ankara gold üyeler hariç herkese %10 indirim.":                          audience.NeedsDecision,
		"Bursalılara gold üyeler hariç %10 indirim":                              audience.Ready,
		"30 yaş üstüne gold üyeler hariç %10 indirim":                            audience.Ready,
		"Gold üyelerimize Bursa'dakiler hariç %10 indirim":                       audience.Ready,
		"Bursa'dakiler ile gold üyeler hariç herkese %10 indirim.":               audience.NeedsDecision,
		"Bursa'dakiler, gold üyeler hariç herkese %10 indirim.":                  audience.NeedsDecision,
		"Son 30 günde sepetine ürün ekleyip hiçbir alışveriş yapmayan üyelere":   audience.NeedsDecision,
		"Son 30 günde sepete ekleyip hiçbirşey almayan üyelere":                  audience.NeedsDecision,
		"Bursa'daki gold üyeler hariç herkese %10 indirim.":                      audience.NeedsDecision,
		"Son 30 günde alışveriş yapan gold üyeler hariç herkese":                 audience.NeedsDecision,
		"Herkese değil, sadece öğretmenlere %20 indirim verelim.":                audience.NeedsDecision,
		"Trabzon dışında herkese kargo bedava.":                                  audience.NeedsDecision,
		"Trabzon haricinde herkese kargo bedava.":                                audience.NeedsDecision,
		"Hedef kitle: Bütün müşteriler. Hariç: Gold üyeler. Teklif: %10":         audience.NeedsDecision,
		"Bütün müşterilere %10 indirim, 18 yaş altına göndermeyelim.":            audience.NeedsDecision,
		"Herkese yazalım, gold üyelere gitmesin.":                                audience.NeedsDecision,
		"Konya'daki müşterilere, gold üyeler hariç, %10 indirim":                 audience.Ready,
		"Gold üyeler, Kayseri'dekiler hariç. Herkese iyi günler":                 audience.Ready,
		"Son 30 günde alışveriş yapan herkese %10 indirim, gold üyeler hariç":    audience.Ready,
		"Gold üyeler, Kayseri'dekiler hariç. %10 indirim":                        audience.Ready,
		"Konya'daki müşterilere, gold üyeler hariç herkese %10 indirim":          audience.NeedsDecision,
		"Konya'daki müşterilere gold üyeler hariç %10 indirim":                   audience.Ready,
		"Gold üyeler kaçırmasın, %10 indirim":                                    audience.Ready,
		"Şehir içi hariç herkese kargo bedava":                                   audience.NeedsDecision,
		"Gold üyeler bu fırsatı kaçırmasın, %10 indirim":                         audience.Ready,
		"Bunun dışında herkese %10 indirim":                                      audience.Ready,
		"Son 30 günde sepetine ürün ekleyip hiç bir şey satın almayan üyelere":   audience.NeedsDecision,
		"Bugüne kadar hiçbir alışveriş yapmamış müşterilere %15 indirim.":        audience.NeedsDecision,
		"Sepetine eklediği hiçbir ürünü almayan müşterilere hatırlatma yapalım.": audience.Ready,
		"Gold ve platin olmayan üyeler hariç, herkese":                           audience.NeedsDecision,
		"Son 30 günde alışveriş yapmadığını bildiğimiz üyelere":                  audience.NeedsDecision,
	} {
		result, _, err := read(t, brief)
		if err != nil || result.Outcome != want {
			t.Errorf("%q: %s, %q, %v; want %s", brief, result.Outcome, result.Problems, err, want)
		}
		// "Altın" is a tier, and in the name of a town it is none.
		if strings.HasPrefix(brief, "Altın") && result.Reading.Segment.Rule != nil {
			t.Errorf("%q: %+v, want no rule", brief, result.Reading.Segment.Rule)
		}
		if strings.HasPrefix(brief, "Bütün") && result.Reading.Segment.Scope != segment.Everyone {
			t.Errorf("%q: %+v, want everyone", brief, result.Reading.Segment)
		}
	}
}

// A "hariç" is about every phrase that leads up to it, and about no other one.
func TestWhatAnExceptionIsAbout(t *testing.T) {
	for brief, want := range map[string][]string{
		"Konya'daki müşterilere %10 indirim verelim, 30 yaş altı ve gold üyeler hariç.":   {"30 yaş altı"},
		"Bursa'daki 30 yaş altı gold üyeler hariç herkese %10 indirim.":                   {"Bursa'daki", "30 yaş altı"},
		"Bursa'dakiler, 30 yaş altı müşteriler ve gold üyeler hariç herkese %10 indirim.": {"Bursa'dakiler", "30 yaş altı müşteriler"},
		// Everybody is named in front, in the same sentence or before it.
		"Herkese yazalım, Bursa'dakiler, gold üyeler hariç.":     {"Bursa'dakiler"},
		"Herkese %10 indirim, Bursa'dakiler, gold üyeler hariç.": {"Bursa'dakiler"},
		"Hedef kitle: herkes. Bursa'dakiler, gold üyeler hariç.": {"Bursa'dakiler"},
		"Herkese yazalım, gold üyelere gönderilmesin.":           {"gold üyelere gönderilmesin"},
		// The phrase that is left out is a question itself.
		"Bursa'daki 30 yaş altı müşteriler hariç herkese %10 indirim.": {"Bursa'daki", "30 yaş altı müşteriler hariç"},
		"Bursa'daki gold olmayanlar hariç herkese %10 indirim.":        {"Bursa'daki", "gold olmayanlar hariç"},
		"Herkese yazalım, Bursa'daki gold üyeler dahil değil.":         {"Bursa'daki", "gold üyeler dahil değil"},
		"Hariç: Bursa'daki gold üyeler\nHerkese %10 indirim":           {"Hariç: Bursa'daki", "gold üyeler"},
		"Herkese yazalım. Hariç: gold üyeler, Bursa'dakiler.":          {"Hariç: gold üyeler", "Bursa'dakiler"},
		// It is the nearest group that gets nothing, and what leads up to it.
		"Herkese yazalım, gold üyelere SMS göndermeyelim.":                                              {"gold üyelere SMS göndermeyelim"},
		"Gold üyelere mesaj göndermeyelim, herkese %10 indirim.":                                        {"Gold üyelere mesaj göndermeyelim"},
		"Gold üyelere bu %10 indirimi duyurmayalım, herkese yazalım":                                    {"Gold üyelere"},
		"Konya'daki müşterilere yazalım ama gold üyelere göndermeyelim":                                 {"gold üyelere göndermeyelim"},
		"Bursa'daki gold üyelere SMS atmayalım, herkese yazalım":                                        {"Bursa'daki", "gold üyelere SMS atmayalım"},
		"Gold üyelere, Bursa'dakilere göndermeyelim, herkese yazalım.":                                  {"Gold üyelere", "Bursa'dakilere göndermeyelim"},
		"Gold üyelere, Bursa'dakilere göndermiyoruz, diğer herkese yazalım.":                            {"Gold üyelere", "Bursa'dakilere göndermiyoruz"},
		"Gold üyeler, Kayseri'dekiler hariç, herkese %10 indirim.":                                      {"Gold üyeler"},
		"Gold üyeler, Kayseri'dekiler hariç. Kampanyayı herkese açık bir dille anlatalım.":              nil,
		"Gold üyeler, Kayseri'dekiler hariç\nKampanyayı herkese açık bir dille anlatalım.":              nil,
		"Gold üyeler, Kayseri'dekiler hariç\nherkese %10 indirim":                                       {"Gold üyeler"},
		"Herkese yazalım, gold üyelere gönderilmemeli diye düşünüyoruz.":                                {"gold üyelere gönderilmemeli"},
		"Herkese yazalım, gold üyelere hatırlatma mesajı göndermiyoruz.":                                {"gold üyelere hatırlatma mesajı göndermiyoruz"},
		"Herkese yazalım, gold üyelere hatırlatma SMS'i göndermiyoruz.":                                 {"gold üyelere hatırlatma SMS'i göndermiyoruz"},
		"Herkese yazalım, gold üyelere yorum yazma kampanyasını duyurmuyoruz.":                          {"gold üyelere yorum yazma kampanyasını duyurmuyoruz"},
		"Herkese yazalım, gold üyelere okuma yazma setlerini göndermiyoruz.":                            {"gold üyelere okuma yazma setlerini göndermiyoruz"},
		"Herkese yaz, gold üyelere gönderme kampanyayı.":                                                {"gold üyelere gönderme"},
		"Gold üyelere yazma! Zamanı geldi, herkese yaz.":                                                {"Gold üyelere yazma"},
		"Gold üyelere göndermek istiyoruz ama platin üyelere değil.":                                    {"platin üyelere değil"},
		"Gold üyelere göndermek yeterli platin üyelere değil.":                                          {"platin üyelere değil"},
		"Herkese yazalım, gold üyelere göndermeye niyetimiz yok.":                                       {"gold üyelere göndermeye niyetimiz yok"},
		"Bursa'daki müşterilere göndermeyi planlıyoruz ama gold üyelere gerek yok.":                     {"gold üyelere gerek yok"},
		"Gold üyeler bu listede kalmasın, herkese yazalım.":                                             {"Gold üyeler bu listede kalmasın"},
		"Herkese yazalım, gold üyeler bu ay mesaj beklemesin.":                                          {"gold üyeler bu ay mesaj beklemesin"},
		"Gold üyeler bu gönderime dahil edilmemeli, herkese yazalım.":                                   {"Gold üyeler bu gönderime dahil edilmemeli"},
		"Gold üyeleri dahil etme, herkese yaz.":                                                         {"Gold üyeleri dahil etme"},
		"Gold üyeleri listeye alma, herkese yaz.":                                                       {"Gold üyeleri listeye alma"},
		"Gold üyeleri ekleme, herkese yaz.":                                                             {"Gold üyeleri ekleme"},
		"Gold üyeler bu mesajı alma durumunda.":                                                         nil,
		"Gold üyeler bu mesajı almasın, herkese yazalım.":                                               {"Gold üyeler bu mesajı almasın"},
		"Herkese yazalım, gold üyelere göndermekten vazgeçtik.":                                         {"gold üyelere göndermekten vazgeçtik"},
		"Gold üyelere yazma ama herkese yaz.":                                                           {"Gold üyelere yazma"},
		"Herkese yaz ama gold üyelere mesaj atma lütfen.":                                               {"gold üyelere mesaj atma"},
		"Gold üyelere gönderme ama herkese yaz.":                                                        {"Gold üyelere gönderme"},
		"Herkese yazalım, gold üyelere göndermeyiniz.":                                                  {"gold üyelere göndermeyiniz"},
		"Herkese yazalım, gold üyelere gitmesini istemiyoruz.":                                          {"gold üyelere gitmesini istemiyoruz"},
		"Gold üyelere yazalım. Hafta sonu göndermeyelim.":                                               nil,
		"Gold üyelere yazalım, gece SMS atmayalım.":                                                     nil,
		"Son 30 günde siteye giren Bursa'daki 30 yaş altı gold üyeler hariç herkese kargo bedava olsun": {"Son 30 günde siteye giren", "Bursa'daki", "30 yaş altı"},
	} {
		result, _, err := read(t, brief)
		var open []string
		for _, p := range audience.Open(result.Reading.Phrases, result.Reading.Segment) {
			open = append(open, p.Text)
		}
		if err != nil || !slices.Equal(open, want) {
			t.Errorf("%q: open %q, %v; want %q", brief, open, err, want)
		}
	}
}

// What is said to a group that gets nothing is for nobody: neither its channel nor
// its discount. Only when the brief has no other offer, it is that one, since nobody
// would be told that it is missing.
func TestTheOfferInsideAQuestion(t *testing.T) {
	both := []string{"sms", "email"}
	for brief, want := range map[string]struct {
		open, discount string
		channels       []string
	}{
		"Gold üyelere %20 indirim verelim ama mesaj çok uzun olmasın.":                 {"Gold üyelere", "%20 indirim", both},
		"Herkese yazalım, gold üyelere %20 indirim SMS'i göndermeyelim.":               {"gold üyelere", "%20 indirim", both},
		"Gold üyelere %50 indirimi duyurmayalım, herkese %10 indirim verelim.":         {"Gold üyelere %50 indirimi duyurmayalım", "%10 indirim", both},
		"Gold üyelere SMS gönderelim ancak mesaj uzun olmasın.":                        {"Gold üyelere", "", []string{"sms"}},
		"Gold üyelere SMS gönderelim ama mesaj çok uzun olmasın.":                      {"Gold üyelere", "", []string{"sms"}},
		"%10 indirim başladı. Gold üyelere e-posta gönderelim fakat fiyat yazmayalım.": {"Gold üyelere", "%10 indirim", []string{"email"}},
		"Herkese yazalım, gold üyelere 10 Ocak'a kadar SMS göndermeyelim.":             {"gold üyelere 10 Ocak'a kadar SMS göndermeyelim", "", both},
	} {
		result, _, err := read(t, brief)
		open := audience.Open(result.Reading.Phrases, result.Reading.Segment)
		if err != nil || len(open) != 1 || open[0].Text != want.open || result.Reading.Offer.Discount != want.discount || !slices.Equal(result.Reading.Channels, want.channels) {
			t.Errorf("%q: open %+v, offer %+v, channels %q, %v; want %+v", brief, open, result.Reading.Offer, result.Reading.Channels, err, want)
		}
	}
}

// "No SMS for the gold ones" does not choose the channel for everybody else.
func TestAChannelThatSomebodyDoesNotGet(t *testing.T) {
	result, _, err := read(t, "Herkese yazalım, gold üyelere SMS göndermeyelim.")
	if err != nil || !slices.Equal(result.Reading.Channels, []string{"sms", "email"}) {
		t.Errorf("channels %q, %v; want both", result.Reading.Channels, err)
	}
}

// Each word of the two longest lists does what it is there for: a verb that says
// who gets nothing is a question, and a time an offer leaves out is none.
func TestTheListsOfTheMock(t *testing.T) {
	want := map[string]audience.Outcome{}
	for _, verb := range append(strings.Fields("göndermeyelim yollamayalım yazmayalım atmayalım gitmesin iletmeyelim duyurmayın gönderilmesin yollanmasın iletilmesin duyurulmasın atılmasın yazılmasın bildirmeyelim gönderme "+
		"göndermiyoruz yazmıyoruz gitmiyor duyurulmuyor gönderilmeyecek göndermeyeceğiz atmayacağız göndermeyiz gönderilmez gitmesinler göndermemeliyiz gönderilmemeli göndermeyiniz göndermesek göndermemek yazma iletme gönderemiyoruz yazamayız gönderilemez gidemez göndermeden"),
		"haber vermeyelim", "haber verilmesin", "göndermek istemiyoruz", "yazmak istemeyiz", "gönderilmesini istemiyoruz", "göndermemizi istemezler", "göndermeyi planlamıyoruz", "yazmaya gerek yok", "yazmaya hiç gerek yok", "göndermeyi bu ay hiç düşünmüyoruz", "gitmesini istemem", "duyurmamız doğru olmaz", "iletmek istemedik", "yazmaya değmez", "göndermeyi düşünmezdik",
		"göndermeyi tercih etmiyoruz", "göndermemiz doğru değil", "göndermeyi uygun bulmadık", "göndermekten vazgeçtik", "iletmeyi istemezler", "indirim vermeyelim", "göndermeye lüzum yok", "gönderemeyeceğiz", "gönderemedik", "göndermeyi kabul etmeyeceğiz",
		"bu mesajı göstermeyelim", "mesaj çıkmasın", "duyuru yapmayın", "duyuru yapmayınız", "mesaj istemiyoruz", "ulaşmayacağız", "mesaj çıkmayacak", "sunmayız", "ulaşmasınlar", "yollanmaz", "bildirme", "göndermeyi bu ay doğru bulmadık", "göndermeye bu ay için hiç gerek yok", "göndermeyi düşündük ama gerek yok",
		"göndermeye niyetimiz yok", "lüzum yok", "ihtiyaç yok", "duyurulmaz", "indirim verme", "boşuna yazmayalım", "ücretsiz yapmayalım", "göndermekten stok kalmadığı için vazgeçtik", "göndermeye haberleri olduğundan gerek yok", "göndermek sorun olacağından doğru değil",
		"göndermekten SMS ücreti yüzünden vazgeçtik", "göndermeyi düşündüğümüz mesajdan vazgeçtik", "kargoyu ücretsiz yapmıyoruz", "göndermekten vazgeçiyoruz", "göndermekten vazgeçelim", "göndermekten vazgeçin", "göndermekten vazgeçmeye karar verdik", "göndermekten vazgeç", "gönderemem", "duyuru yapma", "duyuru etme", "mesaj yapılmamalı", "duyuru yapmadık", "kampanya sunamaz", "bunu sunamazlar", "göndermeyi kabul etmezler", "göndermeyi uygun bulmadım", "gönderemedim", "gönderemezsiniz", "bu mesajı istemediler") {
		want["Gold üyelere "+verb] = audience.NeedsDecision
	}
	// The same verbs, and they say that somebody does get it.
	for _, verb := range append(strings.Fields("göndermeliyiz yazmalı gönderiyoruz yazacağız gönderilmeli"),
		"göndermeyi planlıyoruz", "yazmaya karar verdik", "göndermek istiyoruz", "göndermemiz gerekiyor", "göndermeniz gerekiyor", "gönderilmesi gerekiyor", "gönderilmesini istiyoruz", "gönderilmesine karar verdik",
		"göndermenin zamanı", "göndermeden önce bana sorun", "göndermeyi unutmayalım", "haber vermek istiyoruz", "haber verme zamanı", "iletme zamanı", "gönderme zamanı geldi", "göndermeni istiyorum", "göndermen gerekiyor", "gönderilmesinde fayda var", "gönderilmesinden önce metni gösterin", "göndermekten vazgeçmedik", "göndermeyi unutmadık", "göndermek istiyoruz, fiyatlar önemli değil", "göndermek istediğimiz mesajın metni henüz hazır değil",
		"bu fırsatı kaçırmasın", "göndermek istediğimiz kaçırılmayacak bir fırsat var", "göndermek istediğimiz ve henüz denemediğimiz bir kampanya var", "göndermek lazım ama acil değil", "bu fırsatı kaçırmamalı", "yazalım sorun çıkmasın", "göndermeyi unutmamalıyız", "beklenmedik bir sürpriz yapalım", "karşı konulamaz bir fırsat sunalım", "yazalım indirimsiz kalmasınlar", "namaz seccadelerini duyuralım", "vazgeçilmez ürünleri tanıtalım", "yazmaktan çekinmeyin", "göndermemizde sorun yok", "okuma yazma setinde %20 indirim", "unutulmayacak bir yılbaşı hazırladık", "göndermeyi planladığımız Korkmaz tencere kampanyası",
		"göndermekten vazgeçmiyoruz", "bu hafta kargo ücreti almıyoruz", "su geçirmez botları duyuralım", "yazmaktan vazgeçmeyelim", "yazmaktan vazgeçmeyiz", "göndermek lazım çünkü haberleri yok", "yazalım indirimden mahrum kalmasınlar", "yazalım habersiz kalmasınlar", "fiyatların artmayacağını duyuralım", "haber vermeyi unutmayalım", "yazalım geç kalmasınlar", "yazalım boşuna beklemesinler", "gönderimi ertelemiyoruz", "yazmayı ihmal etmeyelim", "yazalım çünkü bizi tanımıyorlar", "kargo ücreti alınmayacağını duyuralım", "göndermekte sakınca yok",
		"göndermek istiyoruz çünkü mağazaya gelmiyorlar", "göndermeliyiz çünkü %20 indirim kaçmaz", "özel temsilci atamayı planlıyoruz", "bir hatırlatma yapalım", "hatırlatma yazalım", "göndermeyi Ramazan'da planlıyoruz", "atmaları gerekiyor") {
		want["Gold üyelere "+verb] = audience.Ready
	}
	for _, time := range strings.Split("pazar,pazartesi,salı,çarşamba,perşembe,cuma,cumartesi,cumartesileri,ocak,şubat,mart,nisan,mayıs,haziran,temmuz,ağustos,eylül,ekim,kasım,aralık,"+
		"hafta sonu,ay sonları,haftaiçi,doğum günü,iş saatleri,yaz ayları,anneler haftası,cuma akşamı,yılbaşı gecesi,resmi tatil,bayramlar,kampanya tarihleri,yılbaşı,bugün,yarın", ",") {
		want["Gold üyelere kargo bedava, "+time+" hariç"] = audience.Ready
	}
	for brief, outcome := range want {
		if result, _, err := read(t, brief); err != nil || result.Outcome != outcome {
			t.Errorf("%q: %s, %+v, %v; want %s", brief, result.Outcome, result.Reading.Phrases, err, outcome)
		}
	}
}

// "Hiçbir ayakkabı" is less than nothing at all. The mock has no category there,
// so it may not take the word as if it said nothing.
func TestAWordThatNarrowsTheBuyingIsTold(t *testing.T) {
	result, _, err := read(t, "Son 6 ayda hiçbir ayakkabı satın almayan müşterilere")
	told := slices.ContainsFunc(result.Reading.Warnings, func(w audience.Warning) bool {
		return w.Kind == audience.UnusedText && strings.Contains(w.Value, "ayakkabı")
	})
	if err != nil || !told {
		t.Errorf("%s, %+v, %v; want the shoes told as unused", result.Outcome, result.Reading.Warnings, err)
	}
}

// What stands right next to a phrase about the audience says who is meant as
// well. A town that the catalogue does not have, or a kind of people, is asked
// about there too: left out, the rule would be for everybody around it.
func TestWhatStandsBesideTheAudience(t *testing.T) {
	for brief, want := range map[string]string{
		// In front of it: a place, somebody who does something, a kind of people.
		"Samsun'daki gold üyelere %10 indirim, kod SAM10.": "Samsun'daki",
		"Samsun’daki gold üyelere %10 indirim":             "Samsun’daki",
		"Samsundaki gold üyelere %10 indirim":              "Samsundaki",
		"SAMSUN'DAKİ GOLD ÜYELERE %10 indirim":             "SAMSUN'DAKİ",
		"Ege bölgesindeki gold üyelere %10 indirim.":       "bölgesindeki",
		"Samsun'daki bütün müşterilere %10 indirim":        "Samsun'daki",
		"Samsun'daki değerli gold üyelere %10 indirim":     "Samsun'daki",
		"Samsun'daki herkese %10 indirim":                  "Samsun'daki",
		"Samsun'daki 30 yaş üstü müşterilere %10 indirim":  "Samsun'daki",
		"Samsun'da oturan gold üyelere %10 indirim":        "oturan",
		"Uygulamayı indiren 30 yaş altı müşterilere":       "indiren",
		"Sadık gold üyelere %10 indirim":                   "Sadık",
		"Geçen kampanyadakiler hariç herkese %10 indirim.": "kampanyadakiler hariç",
		"Kargocular hariç herkese %10 indirim.":            "Kargocular hariç",
		"İndirimciler hariç herkese kargo bedava.":         "İndirimciler hariç",
		"Yorum yapan gold üyelere %10 indirim":             "yapan",
		"Samsun'daki\u00a0gold üyelere %10 indirim":        "Samsun'daki", // pasted from a page
		// A name before "ve" or "veya".
		"Diyarbakır ve İzmir'deki müşterilere %10 indirim.":   "Diyarbakır",
		"Diyarbakır veya İzmir'deki müşterilere %10 indirim.": "Diyarbakır",
		"Elmas ve gold üyelere %10 indirim.":                  "Elmas",
		"Samsun ya da İzmir'deki müşterilere %10 indirim":     "Samsun",
		// Behind it, when it waits for somebody.
		"Bursa'daki öğrencilere %10 indirim.":                                       "öğrencilere",
		"30 yaş üstü kadınlara %10 indirim.":                                        "kadınlara",
		"Kayseri dışındaki öğrencilere %10 indirim.":                                "öğrencilere",
		"Son 30 günde sepetine ürün atmasına rağmen almayan kadınlara %10 indirim.": "kadınlara",
		"Bursalı öğrencilere %10 indirim.":                                          "öğrencilere",
		"İstanbullu kadınlara %10 indirim.":                                         "kadınlara",
		"ANKARALI EMEKLİLERE %10 indirim.":                                          "EMEKLİLERE",
		"Ankaralı emeklilere %10 indirim.":                                          "emeklilere",
		"Bursalı ve Ankaralı gençlere %10 indirim.":                                 "gençlere",
		"Ankaralı olanlara %10 indirim.":                                            "olanlara", // for nothing, but "annesi Ankaralı olanlara" is not
		"25 yaş altı öğrencilere %10 indirim.":                                      "öğrencilere",
		"30 yaşından büyük kadınlara %10 indirim.":                                  "kadınlara",
		"30 yaşından küçük öğrencilere %10 indirim.":                                "öğrencilere",
		"30 yaş ve üzeri kadınlara %10 indirim.":                                    "kadınlara",
		"Bursa'daki tüm öğrencilere %10 indirim.":                                   "öğrencilere",
		"Son 30 günde alışveriş yapan annelere %10 indirim.":                        "annelere",
		"Bursa'daki kadın gold üyelere %10 indirim.":                                "kadın",
		"Son 30 günde satın almamış öğrencilere %10 indirim.":                       "öğrencilere",
		"Son 30 günde alışveriş yapmış kadınlara %10 indirim.":                      "kadınlara",
		"Bursa hariç öğrencilere %10 indirim.":                                      "öğrencilere",
		"Gold hariç kadınlara %10 indirim.":                                         "kadınlara",
		// By the lists of the words themselves.
		"Gold üyelere ve Samsun'dakilere %10 indirim": "Samsun'dakilere",
		"Bursa'daki özel müşterilere %10 indirim.":    "özel müşterilere",
		"Herkese yazalım, çalışanlarımız hariç.":      "çalışanlarımız hariç",
		// "From among them", and "of them", when the next word says to whom.
		"Konya'dakilerden öğrencilere %10 indirim.":                               "öğrencilere",
		"Son 30 günde alışveriş yapanlardan kadınlara %10 indirim.":               "kadınlara",
		"18 yaşından küçüklerin velilerine %10 indirim.":                          "velilerine",
		"Bursa'dakilerin annelerine %10 indirim.":                                 "annelerine",
		"Son 60 günde alışveriş yapan müşterilere, son 7 gün hariç, %10 indirim.": "son 7 gün hariç",
		// These look like a time, or stand behind one.
		"Bu hafta Samsun hariç herkese kargo bedava.":                               "Samsun hariç",
		"Bu ay çalışanlarımız hariç bütün müşterilere %20 indirim.":                 "çalışanlarımız hariç",
		"Hatay ili hariç bütün müşterilere kargo bedava.":                           "ili hariç",
		"İstanbul'daki müşterilere aynı gün teslimatı duyuralım, Bayrampaşa hariç.": "Bayrampaşa hariç",
		"Tatildekiler hariç herkese SMS atalım.":                                    "Tatildekiler hariç",
		"Güneydoğu hariç bütün müşterilere %20 indirim.":                            "Güneydoğu hariç",
		// "From" can be an age, a tier or a window, so it is asked about.
		"18 yaşından itibaren bütün müşterilere %10 indirim.": "itibaren",
		"Gümüşten itibaren tüm üyelere %10 indirim.":          "itibaren",
		// A name in capitals is a name.
		"DİYARBAKIR VE İZMİR'DEKİ MÜŞTERİLERE %10 indirim": "DİYARBAKIR",
		"Son 7 günde sepetini terk eden müşterilere":       "Son 7 günde sepetini terk eden müşterilere",
		"Son 7 günde sepetini terk eden gold üyelere":      "Son 7 günde sepetini terk eden",
		// The spending is not read, so the rule would be about the age alone.
		"30 yaş ve üzeri, toplam harcaması en az 10.000 TL olan müşterilere sadece e-posta ile yazalım.": "olan müşterilere",
	} {
		result, _, err := read(t, brief)
		open := audience.Open(result.Reading.Phrases, result.Reading.Segment)
		if err != nil || result.Outcome != audience.NeedsDecision || len(open) != 1 || open[0].Text != want || open[0].Verdict != audience.Unsupported {
			t.Errorf("%q: %s, %+v, %v; want %q unsupported", brief, result.Outcome, open, err, want)
		}
	}
}

// Each word of the two lists of beside.go does what it is there for: one says which
// gold members are meant, and the other says nothing about them.
func TestTheWordsInFrontOfAGroup(t *testing.T) {
	want := map[string]audience.Outcome{}
	for _, which := range strings.Fields("Sadık Yeni Eski Aktif Kadın Erkek Genç Emekli Öğrenci VIP") {
		want[which+" gold üyelere %10 indirim"] = audience.NeedsDecision
	}
	for _, little := range strings.Fields("Değerli Sevgili Sayın Kıymetli Bütün Tüm Bu") {
		want[little+" gold üyelere %10 indirim"] = audience.Ready
	}
	for brief, outcome := range want {
		if result, _, err := read(t, brief); err != nil || result.Outcome != outcome {
			t.Errorf("%q: %s, %+v, %v; want %s", brief, result.Outcome, result.Reading.Phrases, err, outcome)
		}
	}
	// And past such a word the one that says which is found.
	for _, little := range strings.Fields("değerli sevgili sayın kıymetli bütün tüm bu") {
		brief := "Samsun'daki " + little + " gold üyelere %10 indirim"
		if result, _, err := read(t, brief); err != nil || result.Outcome != audience.NeedsDecision {
			t.Errorf("%q: %s, %v; want a question about Samsun", brief, result.Outcome, err)
		}
	}
}

// The other lists here are by whoever wrote the rule. These are by others. The
// second one is about verbs for sending, with and without a "no".
func TestTheBriefsOfOthers(t *testing.T) {
	for name, want := range map[string]int{"briefs.tsv": 300, "verbs.tsv": 204} {
		file, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for line := range strings.Lines(string(file)) {
			kind, brief, found := strings.Cut(strings.TrimSpace(line), "\t")
			if !found {
				continue
			}
			count++
			goesOn, known := map[string]bool{"stop": false, "needless": false, "go": true, "missed": true}[kind]
			brief = strings.ReplaceAll(brief, `\n`, "\n")
			result, _, err := read(t, brief)
			if err != nil || !known || (result.Outcome == audience.Ready) != goesOn {
				t.Errorf("%s: %q: %s, %+v, %v", kind, brief, result.Outcome, audience.Open(result.Reading.Phrases, result.Reading.Segment), err)
			}
		}
		if count != want {
			t.Errorf("%s: %d briefs were read, want %d", name, count, want)
		}
	}
}

// Two things the mock does not know are asked about apart: whoever goes on
// without the one is still asked about the other.
func TestWhatStandsBesideAnOpenPhrase(t *testing.T) {
	result, _, err := read(t, "Samsun'daki hiç alışveriş yapmayan gold üyelere %10 indirim.")
	var open []string
	for _, p := range audience.Open(result.Reading.Phrases, result.Reading.Segment) {
		open = append(open, p.Text)
	}
	if err != nil || !slices.Equal(open, []string{"Samsun'daki", "hiç alışveriş yapmayan"}) {
		t.Errorf("%s, open: %q, %v", result.Outcome, open, err)
	}
}

// Ordinary briefs with other words next to the audience. None of them says
// who else is meant, so the mock goes on.
func TestWhatMayStandBesideTheAudience(t *testing.T) {
	for _, brief := range []string{
		"Artık gold üyelere kargo bedava.",
		"Bu hafta gold üyelere %10 indirim.",
		"Yeni sezonda gold üyelere %10 indirim.",
		"Yeni sezon için gold üyelere %10 indirim.",
		"Kış indirimini gold üyelere duyuralım.",
		"Kış indirimini İzmir'deki müşterilere duyuralım.",
		"Merhaba, İzmir'deki müşterilere %10 indirim.",
		"Yılbaşı geldi, Bursa ve İzmir'deki müşterilere %10 indirim.",
		"Kampanyayı hazırlayalım ve İzmir'deki müşterilere duyuralım.",
		"İzmir'deki değerli müşterilerimize %10 indirim.",
		"İzmir'deki tüm gold üyelere %10 indirim.",
		"İzmirli müşterilere %10 indirim.",
		"Son 30 günde alışveriş yapmamış müşterilere %10 indirim.",
		"Bursa hariç bütün müşterilere %10 indirim.",
		"Bursa hariç %10 indirim, herkese duyuralım.",
		"Herkese duyuralım, Bursa hariç kargo bedava.",
		"İzmirli gold üyelere %10 indirim.",
		"İzmirli tüm üyelerimize %10 indirim.",
		"İzmirlilere %10 indirim.",
		"İzmir'deki, 30 yaş üstü gold üyelere %10 indirim.",
		"30 yaş üstü ve son 10 günde siteye giren müşterilere %10 indirim.",
		"30 yaş üstü olup son 10 günde siteye girenlere %10 indirim.",
		"Gold üyelere ayakkabılara özel %10 indirim.",
		"Bursa'dakilere montlara özel %10 indirim.",
		"İstanbul'da yaşayanlara yeni ürünleri tanıtalım.",
		"Gold üyelerimize ürünlerimizi tanıtalım, sitedeki ürünlere %10 indirim.",
		"Gold üyelere sepetlerindeki ürünler için %10 indirim.",
		"Bursa'daki müşterilere yeni mağazamızı ve hediyelerimizi anlatalım.",
		"Gold ve platin üyelere teşekkür edelim, Kadıköy'deki mağazamız açıldı.",
		"Bütün müşterilere yeni ürünleri tanıtalım.",
		"Herkese yeni ürünlerimizi tanıtalım.",
		"BURSA'DAKİ MÜŞTERİLERE %10 indirim.",
		"BURSA'DAKİ  MÜŞTERİLERE %10 indirim.",
		"bursadaki uyelere %10 indirim",
		"Kayseri dışındaki müşterilere kargo bedava.",
		"İstanbul için yeni sezon ürünlerini tanıtalım.",
		"Değerli gold üyelerimize %10 indirim.",
		"Merhaba, Bursa ve İzmir'deki müşterilere %10 indirim.",
		"30 yaş üstüne kargo bedava",
		"Hemen gold üyelere %10 indirim.",
		"Bir kampanya hazırla ve herkese duyur.",
		"Yeni kampanya ile gold üyelere teşekkür edelim.",
		"Bu yıl da gold üyelere %10 indirim.",
		"Sayın müşterilerimiz, gold üyelere %10 indirim.",
		"30 yaş üstü için yeni ürünler geldi.",
		// A name of the catalogue behind an apostrophe, at the end of the brief.
		"Gold üyelere %10 indirim, yeni mağazamız Café d'İstanbul.",
		"Her şey yeni. Gold üyelere %10 indirim.",
		"Koleksiyon yeni ve\ngold üyelere duyuralım.",
		"Bu yıl Anneler Günü da gold üyelere özel %10 indirim.",
		"yeni kampanya ile izmir'deki üyelere teşekkür edelim",
		"Gold üyeye ürünlere özel %10 indirim.",
		// When an offer does not hold.
		"Gold üyelere kargo bedava, hafta sonu hariç.",
		"Gold üyelere kargo bedava, hafta sonları hariç.",
		"Gold üyelere kargo bedava, pazar hariç.",
		"Gold üyelere kargo bedava, pazar günleri hariç.",
		"Gold üyelere kargo bedava, resmi tatiller hariç.",
		"Gold üyelere kargo bedava, 31 Aralık hariç.",
		"Bursa'dakilerin dikkatine, %10 indirim.",
		// Nouns that end like a "do not", and "atlamak".
		"Gold üyeler bu fırsatı atlamasın, %10 indirim.",
		"Gold üyeleri atlamayalım, %10 indirim.",
		"Gold üyelere seviye atlama fırsatı, %10 indirim.",
		"Gold üyelere okuma yazma setlerinde %20 indirim.",
		"Gold üyelere konsere gitme fırsatı verelim.",
		"Gold üyelere yorum yazma kampanyası, %10 indirim.",
		// Everybody is not who gets it here, so the comma makes no list.
		"Bu kez bütün müşteriler değil, gold üyelere, Kayseri'dekiler hariç, %10 indirim.",
		"Bu kez bütün müşteriler değil, gold üyeler, Kayseri'dekiler hariç, %10 indirim.",
		"Gold üyelere kargo bedava, hafta içi hariç.",
		"Gold üyelere kargo bedava, haftasonu hariç.",
		"Gold üyelere kargo bedava, pazarları hariç.",
		"Gold üyelere kargo bedava, ocak ayı hariç.",
		"Gold üyelere %10 indirim, özel günler hariç.",
		"Gold üyelere %10 indirim, yılbaşı gecesi hariç.",
		"Yılbaşı geldi, gümüş ve platin üyelere %10 indirim.",
		"Kış indirimi başladı ve gold üyelere kargo bedava.",
		"yılbaşı geldi, bursa ve izmir'deki üyelere %10 indirim",
		"Gold üyelere %20 indirim, indirimli ürünler hariç.",
		"Gold üyelere KDV hariç 500 TL indirim.",
		"Yeni modeli gold üyelere tanıtalım.",
		"Yeni sezonla ilgili gold üyelere bilgi verelim.",
		"Kampanyanın son 3 gününde gold üyelere ek %10 indirim verelim.",
		"Hedef: 30 yaş üstü\nKampanya: kışlıklarda %20 indirim.",
		"Hedef kitle: 30 yaş üstü\nKampanya: %10 indirim",
		"Gold üyelere %10 indirim\nYeni montlar geldi\nMüşterilerimize samimi bir dille yazalım",
		"kampanyayı hazırlayalım ve izmir'deki müşterilere duyuralım.",
		"İstanbul için yeni ürünlere %10 indirim.",
		"Gold'a özel kampanya",
		"Kadıköy'deki mağazamızda gold üyelere %10 indirim",
		"İstanbul için, kuralı elle yazılan bir kampanya",
		"Son 30 günde alışveriş yapan herkese %10 indirim.",
		"Gold ve platin üyelere, Konya'dakiler hariç, %10 indirim.",
		"Yılbaşına özel İstanbul'daki müşterilere %10 indirim.",
		"Mağazamızdaki tüm ürünlerde gold üyelere %10 indirim.",
		"Kadıköy'deki mağazamızın açılışına gold üyeleri davet edelim.",
		"Yeni gelen montları İstanbul'daki müşterilere tanıtalım.",
		"Son 30 günde siteye giren ama alışveriş yapmayan müşterilere %10 indirim.",
		"Son 30 günde siteye giren fakat alışveriş yapmayan müşterilere %10 indirim.",
		"Son 30 günde siteye giren ancak alışveriş yapmayan müşterilere %10 indirim.",
		"Bu haziran gold üyelere %10 indirim.",
		"Konya'dakilerden özür dileyelim.",
		"Son 30 günde alışveriş yapanlardan yorum isteyelim.",
		"Son 14 günde sepetini doldurup almayan müşterilere hatırlatma yapalım.",
	} {
		if result, _, err := read(t, brief); err != nil || result.Outcome != audience.Ready {
			t.Errorf("%q: %s, %+v, %v; want ready", brief, result.Outcome, audience.Open(result.Reading.Phrases, result.Reading.Segment), err)
		}
	}
}

// A verb in a form that the mock does not know may say the opposite, "not three
// times" is not "never", and a "no" behind a phrase turns it around. It asks, and
// makes no condition of any of them, so that none is left when somebody goes on.
func TestAVerbThatTheMockDoesNotKnow(t *testing.T) {
	for _, brief := range []string{
		"Son 30 günde alışveriş yapmadıysanız %10 indirim",
		"Son 3 ayda hiç alışveriş yapmadılar",
		"Son 30 günde alışveriş yapmayıp bizi unutanlara",
		"Son 30 günde siteye girmediler",
		"Son 30 günde sitemizi ziyaret etmediyseniz",
		"Toplam en az 5.000 TL harcamayan müşterilere",
		"Toplam en az 5.000 TL harcamamış müşterilere",
		"Son 30 günde en az 3 kez alışveriş yapmayan müşterilere",
		"Son 30 günde en az 1 kez alışveriş yapmayan müşterilere",
		"Son 30 günde siteye en az 3 kez girmeyen müşterilere",
		"Son 30 günde alışveriş yapanlar hariç herkese",
		"Son 10 günde siteye giren müşteriler HARİÇ herkese",
		"Son 14 günde sepetini doldurup almayanlar dışındaki herkese",
		"30 yaş üstü hariç herkese",
		"30 yaş üstü hariçtir, herkese %10 indirim",
		"30 yaş üstü olmayanlara %10 indirim",
		"Bursa'da yaşamayanlara %10 indirim",
		"Gold olanlar hariç herkese",
		"Gold olmayanlar hariç müşterilere yazalım.",
		"Gold olmayan üyeler hariç %10 indirim",
		"Konya'da olmayanlar hariç herkese %10 indirim",
		"Konya'da olmayan müşteriler dışındaki herkese",
		"Gold değil herkese",
		"Gold üye değilseniz %10 indirim",
		"Son 30 günde alışveriş yapmış olanlar hariç herkese",
		"Son 30 günde alışveriş yapan kişiler hariç herkese",
		"Toplam en az 5.000 TL harcayanlar hariç herkese",
	} {
		result, _, err := read(t, brief)
		if err != nil || result.Outcome != audience.NeedsDecision || result.Reading.Segment.Rule != nil {
			t.Errorf("%q: %s, %+v, %v; want a question and no rule", brief, result.Outcome, result.Reading.Segment.Rule, err)
		}
		if d := result.Reading.Offer.Discount; d != "" && d != "%10 indirim" {
			t.Errorf("%q: the offer is %q", brief, d)
		}
	}
}

// The words that make the mock fail, each in its own way.
func TestTheSignals(t *testing.T) {
	for word, want := range map[string]struct {
		outcome audience.Outcome
		calls   int
		isError bool
	}{
		"mock:ret":    {audience.Refused, 1, false},
		"mock:kesik":  {audience.Failed, 2, false},
		"mock:sema":   {audience.Failed, 2, false},
		"mock:mesgul": {"", 2, true},
		"mock:kopuk":  {"", 2, true},
	} {
		result, calls, err := read(t, "Bursa'daki müşterilere "+word)
		if result.Outcome != want.outcome || calls != want.calls || (err != nil) != want.isError {
			t.Errorf("%s: %s after %d calls, %v; want %+v", word, result.Outcome, calls, err, want)
		}
	}
}

// A text comes in pieces that can be seen, and a reading at once.
func TestSlowly(t *testing.T) {
	const pause = 20 * time.Millisecond
	server := httptest.NewServer(mockclaude.Handler(mockclaude.Slowly(mockclaude.Marketing, pause)))
	defer server.Close()
	claude, err := llm.New("test-key", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(field string) (pieces int, took time.Duration) {
		began := time.Now()
		_, err := claude.Ask(context.Background(), llm.Request{Model: "claude-opus-5-6", Effort: "low", MaxTokens: 100,
			User: "<offer>\nindirim: %10 indirim\n</offer>",
			Schema: map[string]any{"type": "object", "additionalProperties": false, "required": []any{field},
				"properties": map[string]any{field: map[string]any{"type": "string"}}},
			OnText: func(string) { pieces++ }})
		if err != nil && field == "body" {
			t.Fatal(err)
		}
		return pieces, time.Since(began)
	}
	pieces, took := ask("body")
	if pieces < 5 || took < time.Duration(pieces)*pause {
		t.Errorf("%d pieces of a text came in %v, with a pause of %v before each", pieces, took, pause)
	}
	if mockclaude.Slowly(mockclaude.Marketing, pause)(mockclaude.Request{User: "<brief>\nx\n</brief>"}).Pause != 0 {
		t.Error("a reading waits, and nobody sees it come")
	}
}

// The examples of the page (frontend/src/words.ts) end the way their names
// promise. Whoever tries the system begins with them.
func TestTheExamplesOfThePage(t *testing.T) {
	for brief, want := range map[string]audience.Outcome{
		"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.": audience.Ready,
		"Bursa'daki gold üyelerimize %20 indirim yapalım. Kod BURSA20, son gün 10 Ocak. Samimi bir dille.":                                          audience.Ready,
		"Son 14 günde sepetini doldurup almayan müşterilere SMS ile hatırlatma yapalım.":                                                            audience.Ready,
		"İzmir'deki podcast dinleyen müşterilere %10 indirim, kod SES10.":                                                                           audience.NeedsDecision,
		"Sitemizi hiç ziyaret etmemiş gümüş üyelere 100 TL indirim, kod GERIGEL100.":                                                                audience.NeedsDecision,
		"Bütün müşterilere %10 indirim, kod HERKES10.":                                                                                              audience.Ready,
		"Eskişehir'deki platin üyelere 250 TL indirim, kod ESK250.":                                                                                 audience.Ready,
	} {
		result, _, err := read(t, brief)
		if err != nil || result.Outcome != want {
			t.Errorf("%q: %s, %+v, %v; want %s", brief, result.Outcome, result.Reading.Phrases, err, want)
		}
	}
}

// An amount with a part behind the comma is taken whole, and not from the comma on.
func TestAnOfferInLiraAndCents(t *testing.T) {
	result, _, err := read(t, "Konya'daki müşterilere 12,50 TL indirim")
	if err != nil || result.Reading.Offer.Discount != "12,50 TL indirim" || len(result.Reading.Warnings) != 0 {
		t.Errorf("%+v, %+v, %v", result.Reading.Offer, result.Reading.Warnings, err)
	}
}
