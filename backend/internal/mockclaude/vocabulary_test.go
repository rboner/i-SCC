package mockclaude_test

import (
	"context"
	"net/http/httptest"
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
	for brief, want := range map[string]int{
		"Konya'daki ya da gold üyelere yazalım.": 1, "Son 10 günde siteye girenlere veya 30 yaş üstü müşterilere": 1,
		"Konya'daki ya da gold üyelere veya 30 yaş üstü müşterilere yazalım.": 2,
		"Konya'daki müşterilere, ya da gold üyelere yazalım.":                 1,
		"Konya'da olan ya da gold üyelere yazalım.":                           1,
		"Konya'daki müşterilere %10 indirim, ya da gold üyelere":              1,
	} {
		result, _, err := read(t, brief)
		if open := audience.Open(result.Reading.Phrases, result.Reading.Segment); err != nil || result.Outcome != audience.NeedsDecision || len(open) != want {
			t.Errorf("%q: %s, %+v, %v; want %d open", brief, result.Outcome, result.Reading.Phrases, err, want)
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
		"Konya ve Adana'da yaşayan müşterilere": {{Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"Konya", "Adana"}}},
		"Kayseri'dekiler hariç, gümüş ya da platin üyelere": {
			{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}},
			{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.In, Values: []string{"silver", "platinum"}}},
		"Son 14 günde sepetini doldurup almayan müşterilere": {{Type: segment.CartAbandoned, WithinDays: day(14)}},
		"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.": {
			{Type: segment.CartAbandoned, WithinDays: day(30)},
			{Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"İstanbul"}}},
		"Son 7 günde sepete ekleyip satın almayan üyelere": {{Type: segment.CartAbandoned, WithinDays: day(7)}},
		"Son 2 haftada en az 3 kez alışveriş yapanlara":    {{Type: segment.Event, Event: segment.Purchase, Operator: segment.Happened, WithinDays: day(14), MinCount: day(3)}},
		"Son 3 ayda hiç alışveriş yapmayan müşterilere":    {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(90)}},
		"Son 10 günde siteye girenlere":                    {{Type: segment.Event, Event: segment.Visit, Operator: segment.Happened, WithinDays: day(10)}},
		"30 yaşın altındaki müşterilere":                   {{Type: segment.Number, Field: segment.Age, Operator: segment.LessThan, Value: &age}},
		"30 yaş altı üyelere":                              {{Type: segment.Number, Field: segment.Age, Operator: segment.LessThan, Value: &age}},
		"Son 10 günde en az 3 kez siteye girenlere":        {{Type: segment.Event, Event: segment.Visit, Operator: segment.Happened, WithinDays: day(10), MinCount: day(3)}},
		"Son 10 günde siteye en az 3 kez girenlere":        {{Type: segment.Event, Event: segment.Visit, Operator: segment.Happened, WithinDays: day(10), MinCount: day(3)}},
		"Son 60 günde hiç siteye girmeyen müşterilere":     {{Type: segment.Event, Event: segment.Visit, Operator: segment.NotHappened, WithinDays: day(60)}},
		"Bursa haricinde":                                  {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Bursa"}}},
		"Kayseri'dekiler hariçtir":                         {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Gold olmayanlara":                                 {{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.NotIn, Values: []string{"gold"}}},
		"Kayseri'dekiler HARİÇ":                            {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Kayseri DIŞINDAKİ müşterilere":                    {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Kayseri dışındaki müşterilere":                    {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Gold olmayan üyelere":                             {{Type: segment.Attribute, Field: "loyalty_tier", Operator: segment.NotIn, Values: []string{"gold"}}},
		"Konya'da olmayan müşterilere":                     {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Konya"}}},
		"Kayseri'dekiler Hariç":                            {{Type: segment.Attribute, Field: "city", Operator: segment.NotIn, Values: []string{"Kayseri"}}},
		"Son 30 günde alışveriş yapMAYAN müşterilere":      {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(30)}},
		"Son 30 günde satın alma yapanlara":                {{Type: segment.Event, Event: segment.Purchase, Operator: segment.Happened, WithinDays: day(30)}},
		"Son 30 günde satın almamış müşterilere":           {{Type: segment.Event, Event: segment.Purchase, Operator: segment.NotHappened, WithinDays: day(30)}},
		"istanbul'daki müşterilere":                        {{Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"İstanbul"}}},
		"30 yaş üstü müşterilere":                          {{Type: segment.Number, Field: segment.Age, Operator: segment.AtLeast, Value: &age}},
		"En fazla 30 yaşında olan müşterilere":             {{Type: segment.Number, Field: segment.Age, Operator: segment.AtMost, Value: &age}},
		"30 yaşın üzerindeki müşterilere":                  {{Type: segment.Number, Field: segment.Age, Operator: segment.MoreThan, Value: &age}},
		"30 yaşın üstündeki müşterilere":                   {{Type: segment.Number, Field: segment.Age, Operator: segment.MoreThan, Value: &age}},
		"30 yaş ve üzeri müşterilere":                      {{Type: segment.Number, Field: segment.Age, Operator: segment.AtLeast, Value: &age}},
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
		"Son 30 günde sepetine ürün ekleyip hiç alışveriş yapmayan müşterilere":  audience.NeedsDecision,
		"Son 30 günde sepete ekleyip hiçbir ürün almayan müşterilere":            audience.NeedsDecision,
		"Son 30 günde sepetine ürün ekleyip hiçbir alışveriş yapmayan üyelere":   audience.NeedsDecision,
		"Son 30 günde sepete ekleyip hiçbirşey almayan üyelere":                  audience.NeedsDecision,
		"Son 30 günde sepete ekleyip hiçbir şey almayan üyelere":                 audience.NeedsDecision,
		"Sepetine eklediği hiçbir ürünü almayan müşterilere hatırlatma yapalım.": audience.Ready,
		"Son 30 günde sepetine ürün eklemeyen ve alışveriş yapmayan üyelere":     audience.NeedsDecision,
		"Son 30 günde sepetinde ürün olmayan ve satın almayan üyelere":           audience.NeedsDecision,
		"Müşterileri yeniden alışveriş yapmaya çağıralım":                        audience.NeedsDecision,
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
