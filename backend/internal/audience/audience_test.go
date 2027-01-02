package audience

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// An answer that is in order has no fault, and its channels are in the
// order of the rest of the code.
func TestAnAnswerInOrder(t *testing.T) {
	r, faults := check(written(t, "filtered", all(konya, silver), p("Konya'daki", "c1"), p("silver üyelere", "c2")), "Konya'daki silver üyelere duyuralım.")
	if len(faults) != 0 || len(r.Warnings) != 0 {
		t.Errorf("faults %v, warnings %v", faults, r.Warnings)
	}
	if !slices.Equal(r.Channels, []string{"sms", "email"}) || len(Open(r.Phrases, r.Segment)) != 0 || outcome(r) != Ready {
		t.Errorf("the reading: %+v", r)
	}
}

// A brief for one channel is for that channel.
func TestAnAnswerForOneChannel(t *testing.T) {
	for _, channel := range []string{"sms", "email"} {
		a := written(t, "filtered", all(konya), p("Konya'daki", "c1"))
		a.Channels = []string{channel, channel}
		if r, faults := check(a, "Konya'daki müşterilere"); len(faults) != 0 || !slices.Equal(r.Channels, []string{channel}) {
			t.Errorf("only %s: %v, %v", channel, r.Channels, faults)
		}
	}
}

// The mechanical mistakes of the checks 2 to 5, each with its code. An
// answer that has one is not used.
func TestTheMistakesOfAnAnswer(t *testing.T) {
	const brief = "Konya'daki silver üyelere duyuralım, herkese değil."
	for what, c := range map[string]struct {
		a    answer
		want []string
	}{
		"a phrase that is not in the brief": {written(t, "filtered", all(konya), p("Konyalı", "c1")), []string{notInBrief}},
		"an empty phrase":                   {written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: " ", Role: RoleTone}), []string{notInBrief}},
		"a condition nobody asked for":      {written(t, "filtered", all(konya, silver), p("Konya'daki", "c1")), []string{noPhrase}},
		"a condition behind an offer":       {written(t, "filtered", all(konya), Phrase{Text: "Konya'daki", Role: RoleOffer, ConditionIDs: []string{"c1"}}), []string{noPhrase, needlessID}},
		"a mapped phrase without one":       {written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("silver üyelere")), []string{noCondition}},
		"a condition that does not exist":   {written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("silver üyelere", "c9")), []string{unknownID}},
		"an open phrase with a condition":   {written(t, "filtered", all(konya), Phrase{Text: "Konya'daki", Verdict: Unclear, ConditionIDs: []string{"c1"}}), nil},
		"mapped phrases and no rule":        {written(t, "filtered", "null", p("Konya'daki", "c1")), []string{unknownID}},
		"everyone, and nobody said so":      {written(t, "everyone", "null", Phrase{Text: "duyuralım", Role: RoleOther}), []string{everyonePhrases}},
		"everyone, said twice":              {written(t, "everyone", "null", p("herkese", EveryoneID), p("silver üyelere", EveryoneID)), []string{everyonePhrases}},
		"everyone, with a rule":             {written(t, "everyone", all(konya), p("herkese", EveryoneID), p("Konya'daki", "c1")), []string{badRule}},
		"everyone inside a filter":          {written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("herkese", EveryoneID)), []string{unknownID}},
		"one id for two conditions":         {written(t, "filtered", all(konya, strings.Replace(silver, "c2", "c1", 1)), p("Konya'daki", "c1")), []string{badRule}},
		"a window of two years":             {written(t, "filtered", all(strings.Replace(bought, "20", "730", 1)), p("silver üyelere", "c3")), []string{badRule}},
	} {
		if _, faults := check(c.a, brief); !slices.Equal(codesOf(faults), c.want) {
			t.Errorf("%s: %v, want %v", what, faults, c.want)
		}
	}
}

// Every customer: one phrase says so, and it points to the word for it.
func TestEveryone(t *testing.T) {
	r, faults := check(written(t, "everyone", "null", p("bütün müşterilere", EveryoneID)), "Yeni uygulamayı bütün müşterilere duyuralım.")
	if len(faults) != 0 || outcome(r) != Ready || r.Segment.Scope != segment.Everyone || r.Segment.Rule != nil {
		t.Errorf("%+v, %v", r, faults)
	}
}

// A value that the catalogue does not have is no mistake to send back: the
// model could answer with a real one, and nobody would know. The phrase
// becomes unclear, the condition goes, and what is left of the rule stays.
func TestAValueTheCatalogueDoesNotHave(t *testing.T) {
	unknown := `{"id":"c2","type":"attribute","field":"loyalty_tier","operator":"in","values":["silver","elmas"]}`
	r, faults := check(written(t, "filtered", all(konya, unknown), p("Konya'daki", "c1"), p("elmas ve silver üyelere", "c2")), "Konya'daki elmas ve silver üyelere duyuralım.")
	if len(faults) != 0 {
		t.Fatalf("it is a fault: %v", faults)
	}
	open := Open(r.Phrases, r.Segment)
	if len(open) != 1 || open[0].Text != "elmas ve silver üyelere" || open[0].Verdict != Unclear || !strings.Contains(open[0].Note, "elmas") || strings.Contains(open[0].Note, "silver") {
		t.Errorf("open: %+v, want the phrase, unclear, with the one value nobody knows", open)
	}
	if r.Segment.Rule == nil || len(r.Segment.Rule.Conditions) != 1 || r.Segment.Rule.Conditions[0].ID != "c1" || outcome(r) != NeedsDecision {
		t.Errorf("the rule that is left: %+v", r.Segment)
	}

	// The only condition: no rule is left, and that is not everyone.
	alone := `{"id":"c1","type":"event","event":"purchase","operator":"happened","within_days":10,"min_count":null,"category":"bisiklet"}`
	r, faults = check(written(t, "filtered", all(alone), p("son 10 günde bisiklet alanlara", "c1")), "son 10 günde bisiklet alanlara")
	if len(faults) != 0 || r.Segment.Rule != nil || r.Segment.Scope != segment.Filtered || outcome(r) != NeedsDecision || !strings.Contains(r.Phrases[0].Note, "bisiklet") {
		t.Errorf("%+v, %v", r, faults)
	}
}

// A visit is stored without a category. A rule that asks for one would match
// nobody, or with "never" everybody, so the phrase is for a person to decide
// about, like a value the catalogue does not have.
func TestAVisitHasNoCategory(t *testing.T) {
	visit := `{"id":"c1","type":"event","event":"visit","operator":"not_happened","within_days":30,"min_count":null,"category":"elektronik"}`
	const about = "Konya'daki, son 30 günde elektronik bakmayanlara"
	r, faults := check(written(t, "filtered", all(visit, strings.Replace(konya, "c1", "c2", 1)), p("Konya'daki", "c2"), p("son 30 günde elektronik bakmayanlara", "c1")), about)
	if len(faults) != 0 || outcome(r) != NeedsDecision || len(ids(r.Segment)) != 1 || r.Phrases[1].Verdict != Unclear || !strings.Contains(r.Phrases[1].Note, "elektronik") || strings.Contains(r.Phrases[1].Note, "Katalogda") {
		t.Errorf("%+v, %v", r, faults)
	}
	// One phrase with a city that is none as well: each is called what it is.
	r, _ = check(written(t, "filtered", all(visit, strings.NewReplacer("c1", "c2", "Konya", "Atlantis").Replace(konya)), p("Atlantis'te elektronik bakmayanlara", "c1", "c2")), "Atlantis'te elektronik bakmayanlara")
	if note := r.Phrases[0].Note; r.Phrases[0].Verdict != Unclear || note != "Katalogda böyle bir değer yok: Atlantis. Ziyaretlerin kategorisi kayıtlı değil: elektronik." {
		t.Errorf("%q", note)
	}
}

// No rule is an answer when a phrase is open. When none is, the brief does
// not say who it is for.
func TestNoRule(t *testing.T) {
	r, faults := check(written(t, "filtered", "null", Phrase{Text: "Sadık müşterilere", Verdict: Unclear}), "Sadık müşterilere yazalım.")
	if len(faults) != 0 || outcome(r) != NeedsDecision {
		t.Errorf("an open phrase and no rule: %v, %v", outcome(r), faults)
	}
	r, faults = check(written(t, "filtered", "null", Phrase{Text: "samimi bir dille", Role: RoleTone}), "Yeni ürünleri samimi bir dille anlatalım.")
	if len(faults) != 0 || outcome(r) != NoAudience {
		t.Errorf("a brief that names nobody: %v, %v", outcome(r), faults)
	}
}

// What a person decided about a phrase, and a condition that a person took
// out, change what is open.
func TestWhatIsOpen(t *testing.T) {
	filtered := func(ids ...string) segment.Segment {
		var conditions []segment.Condition
		for _, id := range ids {
			conditions = append(conditions, segment.Condition{ID: id})
		}
		return segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: conditions}}
	}
	phrases := []Phrase{
		{Text: "a", Role: RoleAudience, Verdict: Mapped, ConditionIDs: []string{"c1", "c2"}},
		{Text: "b", Role: RoleAudience, Verdict: Unsupported},
		{Text: "c", Role: RoleAudience, Verdict: Unclear, Resolution: Dropped},
		{Text: "d", Role: RoleOffer, Verdict: Unclear},
		{Text: "e", Role: RoleOffer, Verdict: Mapped},
		{Text: "f", Role: RoleOther, Verdict: Unsupported, Resolution: Dropped},
	}
	texts := func(s segment.Segment) string {
		var out []string
		for _, p := range Open(phrases, s) {
			out = append(out, p.Text)
		}
		return strings.Join(out, "")
	}
	if got := texts(filtered("c1", "c2")); got != "bd" {
		t.Errorf("open: %q, want the phrases nobody decided about, whatever they are called", got)
	}
	if got := texts(filtered("c1")); got != "abd" {
		t.Errorf("open after a condition was taken out: %q, want its phrase too", got)
	}
	if got := texts(segment.Segment{Scope: segment.Everyone}); got != "abd" {
		t.Errorf("open after the rule became everyone: %q, want the phrase of the rule too", got)
	}
}

// An open phrase may show what the model would guess. A person decides about
// the phrase, so the guess is not used: its condition goes, unless a mapped
// phrase asks for it too.
func TestAGuessIsNotUsed(t *testing.T) {
	encoded := func(a answer) string { return text(t, a) }
	guess := Phrase{Text: "silver üyelere", Verdict: Unclear, ConditionIDs: []string{"c2"}}
	for what, c := range map[string]struct {
		a     answer
		left  []string
		scope segment.Scope
	}{
		"next to another condition": {written(t, "filtered", all(konya, silver), p("Konya'daki", "c1"), guess), []string{"c1"}, segment.Filtered},
		"the only condition":        {written(t, "filtered", all(silver), guess), nil, segment.Filtered},
		"asked for by another one":  {written(t, "filtered", all(konya, silver), p("Konya'daki", "c1", "c2"), guess), []string{"c1", "c2"}, segment.Filtered},
		"everyone":                  {written(t, "everyone", "null", Phrase{Text: "silver üyelere", Verdict: Unclear, ConditionIDs: []string{EveryoneID}}), nil, segment.Filtered},
	} {
		a, err := decode(encoded(c.a))
		if err != nil {
			t.Fatal(err)
		}
		r, faults := check(a, "Konya'daki silver üyelere")
		if len(faults) != 0 || outcome(r) != NeedsDecision || !slices.Equal(ids(r.Segment), c.left) || r.Segment.Scope != c.scope {
			t.Errorf("%s: %+v, %v", what, r, faults)
		}
		if last := r.Phrases[len(r.Phrases)-1]; last.Verdict != Unclear || len(last.ConditionIDs) != 0 {
			t.Errorf("%s: the phrase is %+v", what, last)
		}
	}
}

// The model cannot decide for a person, and cannot write a field that
// nobody asked for.
func TestDecode(t *testing.T) {
	const good = `{"criteria":[{"source_phrase":"a","role":"audience","note":"","condition_ids":[],"verdict":"unclear"%s}],"scope":"filtered","rule":null,"channels":["sms"],"offer":{"discount":null,"code":null,"ends":null}}`
	a, err := decode(strings.Replace(good, "%s", `,"resolution":"dropped"`, 1))
	if err != nil || a.Criteria[0].Resolution != "" {
		t.Errorf("a resolution of the model: %+v, %v", a, err)
	}
	for what, text := range map[string]string{
		"a field nobody knows": strings.Replace(good, "%s", `,"sql":"drop table"`, 1),
		"half an answer":       good[:60],
		"two answers":          strings.Replace(good, "%s", "", 1) + `{}`,
		"no JSON":              "Elbette, işte kural:",
	} {
		if _, err := decode(text); err == nil {
			t.Errorf("%s was read", what)
		}
	}
}

// A phrase is found in the brief although the two write the letter i, an
// apostrophe, a quotation mark, a space or an accent in another way, and
// not when a word is another one.
func TestAPhraseIsFoundInItsBrief(t *testing.T) {
	brief := spell("İstanbul’daki “sadık”  müşterilere\nışıklı ayakkabı, Diyarbakır'dakilere s\u0327apka.")
	for _, phrase := range []string{
		"İstanbul'daki", "Istanbul'daki", "istanbul‘daki", "ıstanbul´daki", "i\u0307stanbul`daki",
		`"sadık" müşterilere`, "müşterilere ışıklı", "işikli", "Diyarbakir", "şapka",
	} {
		if brief.find(spell(phrase), 0) < 0 {
			t.Errorf("%q was not found", phrase)
		}
	}
	for _, phrase := range []string{"", "  ", "İstanbul", "istanbuldaki", "Sadık", "musterilere", "sapka", "müşteriler ışıklı"} {
		found := brief.find(spell(phrase), 0) >= 0
		if want := phrase == "İstanbul"; found != want {
			t.Errorf("%q: found %v, want %v", phrase, found, want)
		}
	}
}

// What no phrase takes is told in the words of the brief. Small words and
// punctuation are not, unless they stand inside something that is.
func TestWhatIsNotUsed(t *testing.T) {
	for _, c := range []struct {
		brief   string
		phrases []string
		want    []string
	}{
		{"Konya'daki müşterilere duyuralım.", []string{"Konya'daki"}, nil},
		{"Konya'daki müşterilere duyuralım. Pazartesi sabahı gönderilsin.", []string{"Konya'daki"}, []string{"Pazartesi sabahı"}},
		{"Bu kampanya için İzmir'deki üyelere, ve mümkünse öğle arasında, yazalım.", []string{"İzmir'deki üyelere"}, []string{"mümkünse öğle arasında"}},
		// The first phrase of the brief is taken by one, the second by the other.
		{"silver üyelere ve yine silver üyelere", []string{"silver üyelere", "silver üyelere"}, []string{"yine"}},
		{"silver üyelere ve yine silver üyelere", []string{"silver üyelere"}, []string{"yine silver"}},
		{"%20 indirim: tüm montlarda", []string{"indirim"}, []string{"%20", "tüm montlarda"}},
		{"Işıl Işıl vitrinler", nil, []string{"Işıl Işıl vitrinler"}},
		// "Herkese" says who, and is told when nobody took it.
		{"Herkese %10 indirim, Konya'dakilere ücretsiz kargo", []string{"%10 indirim", "Konya'dakilere", "ücretsiz kargo"}, []string{"Herkese"}},
		// A dash or an apostrophe that stands alone is punctuation.
		{"- Konya'daki üyelere - samimi bir dille ' ", []string{"Konya'daki üyelere", "samimi bir dille"}, nil},
	} {
		if got := unused(c.brief, c.phrases); !slices.Equal(got, c.want) {
			t.Errorf("%q with %q: %q, want %q", c.brief, c.phrases, got, c.want)
		}
	}
}

func TestTheValuesOfAnOffer(t *testing.T) {
	for text, want := range map[string][]string{
		"%30 indirim":                        {"%30"},
		"yüzde 30 indirim":                   {"%30"},
		"Yüzde 30":                           {"%30"},
		"30% indirim":                        {"%30"},
		"% 12,5 ve %12,50":                   {"%12.5"},
		"500 TL, ₺500 ve 500 lira":           {"500 TL"},
		"10.000 TL'den 9.999,50 TL'ye":       {"10000 TL", "9999.5 TL"},
		"Kod: KIS20 ve kodu YAZ":             {"KIS20", "YAZ"},
		"KOD YAZ indirim":                    {"YAZ"},
		"Kod: 20YAZ":                         {"20YAZ"},
		"SMS ile TL değil, LED ekran":        nil,
		"kodu SMS ile gönderelim":            nil,
		"kodu E-POSTA ile gönderelim":        nil,
		"kodu EPOSTA ile gönderelim":         nil,
		"kodu E-MAİL ile gönderelim":         nil,
		"kodu EMAIL ile gönderelim":          nil,
		"İndirim kodu TL cinsinden":          nil,
		"İndirim kodu 100TRY değerinde":      {"100 TL"},
		"İndirim kodu 500LIRA değerinde":     {"500 TL"},
		"İndirim kodu 100TL değerinde":       {"100 TL"},
		"İndirim kodu 500LİRA değerinde":     {"500 TL"},
		"İndirim kuponu 2XL bedenlerde":      nil,
		"20YAZ koleksiyonu":                  nil, // nothing says that it is a code
		"Kod yok, 20 gün 3 kez":              nil,
		"Galaxy A54 ve iPhone15":             nil,
		"%20 indirim, kod KIS20, yine KIS20": {"%20", "KIS20"},
		// Spaces that do not break, as in text pasted from a page, and İ.
		"500\u00a0TL ve yüzde\u00a030 indirim": {"%30", "500 TL"},
		"500 LİRA":                             {"500 TL"},
		// A sign belongs to one number, the one it touches.
		"Kod BAHAR50 %20 indirim":           {"%20", "BAHAR50"},
		"500₺ 31 Aralık'a kadar":            {"500 TL"},
		"31 Aralık'a kadar ₺500 100 kişiye": {"500 TL"},
		"30 % indirim, 12 %10":              {"%30", "%10"},
		"Kod KIS20 %30 indirim":             {"%30", "KIS20"},
		"Kod KIS20 % 30 indirim":            {"%30", "KIS20"},
		"kod KIS-20, - 5 TL":                {"5 TL", "KIS-20"},
		"kod KIS20 TL cinsinden":            {"KIS20"},
	} {
		if got := offers(text); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// A word that begins with the name of a day or a month does not name it. Every
// entry of longerWords has its word here, so that none can go without a test.
func TestAWordThatBeginsWithADay(t *testing.T) {
	words := map[string]string{
		"pazartesi": "pazar", "pazarlık": "pazar", "pazarlığa": "pazar", "pazarcı": "pazar", "pazaryeri": "pazar",
		"pazarladığımız": "pazar", "pazarlama": "pazar", "pazarlanan": "pazar", "pazarlasın": "pazar",
		"pazarlatan": "pazar", "pazarlayan": "pazar", "pazarlıyoruz": "pazar",
		"cumartesi": "cuma", "salıncak": "salı", "ocakbaşı": "ocak", "ocaklı": "ocak", "kasımpatı": "kasım", "aralıksız": "aralık", "aralıklı": "aralık",
	}
	for word, day := range words {
		if Mentioned(word+" indirimi", day) {
			t.Errorf("%q is taken for %q", word, day)
		}
	}
	for _, w := range longerWords {
		begins := func(word string) bool { return strings.HasPrefix(plain(word), plain(w[0]+w[1])) }
		if !slices.ContainsFunc(slices.Collect(maps.Keys(words)), begins) {
			t.Errorf("no word here begins with %q", w[0]+w[1])
		}
	}
}

func TestTheNumbersOfAPhrase(t *testing.T) {
	for phrase, want := range map[string][]int64{
		"son 30 günde":             {30},
		"1500.50 TL":               nil,
		"en az 10.000 TL harcamış": {10000},
		"iki haftadır":             {2, 14},
		"son 3 ayda":               {3, 90},
		"son ayda":                 {30},
		"geçen hafta":              {7},
		"son bir yılda":            {1, 365},
		"on beş gün içinde":        {10, 15},
		"otuz günde üç kez":        {3, 30},
		"3'ten fazla alışveriş":    {2, 3, 4},
		"40 yaşın altında":         {39, 40, 41},
		"İstanbul'da yaşayan altı aydır alışveriş yapmayan": {6, 180},
		"30 yaşında altı kez":                               {6, 30},
		"31 yaş altı üyelere":                               {30, 31, 32},
		"31 yaşın altındaki üyelere":                        {30, 31, 32},
		"altı ayda altı kez":                                {6, 180},
		"40 yaşın üzerinde":                                 {39, 40, 41},
		"40 yaşın üstünde":                                  {39, 40, 41},
		"40'tan büyük":                                      {39, 40, 41},
		"40'tan küçük":                                      {39, 40, 41},
		"40'tan az":                                         {39, 40, 41},
		"en fazla 40 yaşında":                               {40},
		"en az üç kez":                                      {3},
		"%20 indirimle 2 kez":                               {2},
		"ayakkabı alan, ayrıca Aydın":                       nil,
		"1.500,75 TL":                                       nil, // a rule takes whole lira only, and a rounded one was not said
		"1.500,00 TL":                                       {1500},
		"son 1,5 yılda":                                     nil,
		"son 2,5 ayda":                                      nil,
		"son bir buçuk yılda":                               {1},
	} {
		if got := slices.Sorted(maps.Keys(wholeNumbers(phrase))); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", phrase, got, want)
		}
	}
}

// The checks 6 to 9 warn and do not stop.
func TestTheWarningsOfAReading(t *testing.T) {
	offer := func(a answer, o Offer) answer { a.Offer = o; return a }
	other := Phrase{Text: "acele edelim", Role: RoleOther}
	saying := map[string]string{
		"no window": "Brief süre belirtmiyor, sistem 30 gün", "a window that was lost": "Brief'teki süre kurala geçmedi, sistem 30 gün",
		"a window that was lost, in words": "Brief'teki süre kurala geçmedi", "shoes are no month": "Brief süre belirtmiyor",
		"a cart and no buying": "Son 20 günde alışveriş yapıp",
	}
	cart := `{"id":"c5","type":"event","event":"cart_add","operator":"happened","within_days":20,"min_count":null,"category":null}`
	for what, c := range map[string]struct {
		brief string
		a     answer
		want  []string
	}{
		"an amount whose kuruş were left out": {"1.500,75 TL'den fazla harcayan müşteriler",
			written(t, "filtered", all(`{"id":"c1","type":"number","field":"lifetime_spend_try","operator":"more_than","value":1500}`), p("1.500,75 TL'den fazla harcayan müşteriler", "c1")), []string{AssumedNumber}},
		"an amount with no kuruş": {"1.500,00 TL'den fazla harcayan müşteriler",
			written(t, "filtered", all(`{"id":"c1","type":"number","field":"lifetime_spend_try","operator":"more_than","value":1500}`), p("1.500,00 TL'den fazla harcayan müşteriler", "c1")), nil},
		"text nobody used":          {"Konya'daki müşterilere, pazartesi sabahı", written(t, "filtered", all(konya), p("Konya'daki", "c1")), []string{UnusedText}},
		"text about something else": {"Konya'daki müşterilere, acele edelim", written(t, "filtered", all(konya), p("Konya'daki", "c1"), other), []string{OtherText}},
		"an offer that was not read": {"Konya'daki müşterilere %20 indirim",
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "%20 indirim", Role: RoleOffer}), []string{OfferMissing}},
		"an offer that was read": {"Konya'daki müşterilere yüzde 20 indirim, kod KIS20",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "yüzde 20 indirim, kod KIS20", Role: RoleOffer}), Offer{Discount: "%20", Code: "KIS20"}), nil},
		"an offer that was made up": {"Konya'daki müşterilere indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim", Role: RoleOffer}), Offer{Discount: "%20", Code: "BAHAR"}), []string{OfferInvented, OfferInvented}},
		"a code that was made up, in small letters": {"Konya'daki müşterilere indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim", Role: RoleOffer}), Offer{Code: "yaz20"}), []string{OfferInvented}},
		"a last day that was made up": {"Konya'daki müşterilere indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim", Role: RoleOffer}), Offer{Ends: "31 Aralık"}), []string{OfferInvented}},
		"an offer without a number that was made up": {"Konya'daki müşterilere indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim", Role: RoleOffer}), Offer{Discount: "ücretsiz kargo"}), []string{OfferInvented}},
		"a last day with another ending": {"Konya'daki müşterilere indirim, pazar gününe kadar",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, pazar gününe kadar", Role: RoleOffer}), Offer{Ends: "pazar günü"}), nil},
		"a last day that is the beginning of another": {"Konya'daki müşterilere indirim, pazartesi gününe kadar",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, pazartesi gününe kadar", Role: RoleOffer}), Offer{Ends: "pazar"}), []string{OfferInvented}},
		"and the other one": {"Konya'daki müşterilere indirim, cumartesiye kadar",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, cumartesiye kadar", Role: RoleOffer}), Offer{Ends: "Cuma"}), []string{OfferInvented}},
		"both days, and the first is meant": {"Konya'daki müşterilere indirim, pazartesi değil pazara kadar",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, pazartesi değil pazara kadar", Role: RoleOffer}), Offer{Ends: "pazar"}), nil},
		"a day that is the beginning of a number": {"Konya'daki müşterilere indirim, son gün ocak 31",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, son gün ocak 31", Role: RoleOffer}), Offer{Ends: "ocak 3"}), []string{OfferInvented}},
		"a last day inside another word": {"Konya'daki müşterilere hepazar indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "hepazar indirim", Role: RoleOffer}), Offer{Ends: "pazar"}), []string{OfferInvented}},
		"both, as the brief has them": {"Konya'daki müşterilere Ücretsiz kargo, son gün 31 Aralık",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "Ücretsiz kargo, son gün 31 Aralık", Role: RoleOffer}), Offer{Discount: "ücretsiz kargo", Ends: "31 Aralık"}), nil},
		"both, with a last letter that an ending changed": {"Konya'daki müşterilere hediye kitabı verelim, 31 Aralığa kadar",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "hediye kitabı verelim, 31 Aralığa kadar", Role: RoleOffer}), Offer{Discount: "hediye kitap", Ends: "31 Aralık"}), nil},
		"a last day that begins another word": {"Konya'daki müşterilere pazarlama indirimi",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "pazarlama indirimi", Role: RoleOffer}), Offer{Ends: "pazar"}), []string{OfferInvented}},
		"a last day with an ending": {"Konya'daki müşterilere indirim, pazara kadar",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, pazara kadar", Role: RoleOffer}), Offer{Ends: "pazar"}), nil},
		"a last day that the brief says is one": {"Konya'daki müşterilere indirim, son gün 31 Aralıktır",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, son gün 31 Aralıktır", Role: RoleOffer}), Offer{Ends: "31 Aralık"}), nil},
		"a last day in front of the offer": {"Konya'daki müşterilere pazardaki indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "pazardaki indirim", Role: RoleOffer}), Offer{Ends: "pazar"}), nil},
		"a last day in front of a dash": {"Konya'daki müşterilere indirim, son gün 31 Aralık-stoklarla sınırlı",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, son gün 31 Aralık-stoklarla sınırlı", Role: RoleOffer}), Offer{Ends: "31 Aralık"}), nil},
		"a last day with two endings": {"Konya'daki müşterilere indirim, son gün 31 Aralıktadır",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, son gün 31 Aralıktadır", Role: RoleOffer}), Offer{Ends: "31 Aralık"}), nil},
		"this Sunday's": {"Konya'daki müşterilere bu pazarki indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "bu pazarki indirim", Role: RoleOffer}), Offer{Ends: "pazar"}), nil},
		"a month that begins another word": {"Konya'daki müşterilere aralıksız destek",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "aralıksız destek", Role: RoleOffer}), Offer{Ends: "aralık"}), []string{OfferInvented}},
		"a last day that begins a verb": {"Konya'daki müşterilere pazarladığımız indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "pazarladığımız indirim", Role: RoleOffer}), Offer{Ends: "pazar"}), []string{OfferInvented}},
		"a day of every week": {"Konya'daki müşterilere pazarları indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "pazarları indirim", Role: RoleOffer}), Offer{Ends: "pazar"}), nil},
		"a last day that begins a trade": {"Konya'daki müşterilere pazarlık payı",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "pazarlık payı", Role: RoleOffer}), Offer{Ends: "pazar"}), []string{OfferInvented}},
		"another day, whose number ends so": {"Konya'daki müşterilere hediye, 131 Aralığa kadar",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "hediye, 131 Aralığa kadar", Role: RoleOffer}), Offer{Discount: "hediye", Ends: "31 Aralık"}), []string{OfferInvented}},
		"another code": {"Konya'daki müşterilere indirim, kod KIS-20",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, kod KIS-20", Role: RoleOffer}), Offer{Code: "KIS-30"}), []string{OfferMissing, OfferInvented}},
		"half of a code": {"Konya'daki müşterilere indirim, kod KIS20",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "indirim, kod KIS20", Role: RoleOffer}), Offer{Code: "KIS2"}), []string{OfferMissing, OfferInvented}},
		"a code nobody could guess": {"Konya'daki müşterilere yaz20 ile indirim",
			offer(written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "yaz20 ile indirim", Role: RoleOffer}), Offer{Code: "yaz20"}), nil},
		"an amount of the audience": {"en az 500 TL harcayan müşterilere",
			written(t, "filtered", all(`{"id":"c1","type":"number","field":"lifetime_spend_try","operator":"at_least","value":500}`), p("en az 500 TL harcayan", "c1")), nil},
		"an amount of both": {"en az 500 TL harcayan müşterilere 500 TL indirim",
			written(t, "filtered", all(`{"id":"c1","type":"number","field":"lifetime_spend_try","operator":"at_least","value":500}`), p("en az 500 TL harcayan", "c1"), Phrase{Text: "500 TL indirim", Role: RoleOffer}), []string{OfferMissing}},
		"numbers the brief says": {"son 20 günde en az 3 kez alanlara", written(t, "filtered", all(bought), p("son 20 günde en az 3 kez alanlara", "c3")), nil},
		"a window named apart": {"en az 3 kez alanlara, son 20 gün yeterli",
			written(t, "filtered", all(bought), p("en az 3 kez alanlara", "c3"), p("son 20 gün yeterli", "c3")), nil},
		"numbers the model made up": {"çok alışveriş yapanlara", written(t, "filtered", all(bought), p("çok alışveriş yapanlara", "c3")), []string{AssumedNumber, AssumedNumber}},
		"a number of another phrase": {"Konya'daki 20 yıllık, son günlerde 3 kez alanlara",
			written(t, "filtered", all(konya, bought), p("Konya'daki 20 yıllık", "c1"), p("son günlerde 3 kez alanlara", "c3")), []string{AssumedNumber}},
		"more than an amount": {"10.000 TL'den fazla harcayan müşteriler",
			written(t, "filtered", all(`{"id":"c1","type":"number","field":"lifetime_spend_try","operator":"more_than","value":10000}`), p("10.000 TL'den fazla harcayan müşteriler", "c1")), nil},
		"an amount that was moved by one": {"10.000 TL'den fazla harcayan müşteriler",
			written(t, "filtered", all(`{"id":"c1","type":"number","field":"lifetime_spend_try","operator":"at_least","value":10001}`), p("10.000 TL'den fazla harcayan müşteriler", "c1")), []string{AssumedNumber}},
		"an age that was moved twice, downwards": {"40 yaşından küçük müşteriler",
			written(t, "filtered", all(`{"id":"c1","type":"number","field":"age","operator":"less_than","value":39}`), p("40 yaşından küçük müşteriler", "c1")), []string{AssumedNumber}},
		"an age that was moved twice": {"40 yaşından büyük müşteriler",
			written(t, "filtered", all(`{"id":"c1","type":"number","field":"age","operator":"more_than","value":41}`), p("40 yaşından büyük müşteriler", "c1")), []string{AssumedNumber}},
		"an age that was moved by one": {"40 yaşından büyük müşteriler",
			written(t, "filtered", all(`{"id":"c1","type":"number","field":"age","operator":"at_least","value":41}`), p("40 yaşından büyük müşteriler", "c1")), nil},
		"an age":                           {"25 yaş ve üzeri", written(t, "filtered", all(`{"id":"c1","type":"number","field":"age","operator":"at_least","value":26}`), p("25 yaş ve üzeri", "c1")), []string{AssumedNumber}},
		"no window":                        {"alışveriş yapmayanlara", written(t, "filtered", all(notSoon), p("alışveriş yapmayanlara", "c4")), []string{AssumedWindow}},
		"a window that was lost":           {"son 14 günde alışveriş yapmayanlara", written(t, "filtered", all(notSoon), p("son 14 günde alışveriş yapmayanlara", "c4")), []string{AssumedWindow}},
		"a window that was lost, in words": {"son iki haftada alışveriş yapmayanlara", written(t, "filtered", all(notSoon), p("son iki haftada alışveriş yapmayanlara", "c4")), []string{AssumedWindow}},
		"shoes are no month": {"en az 2 ayakkabı alanlara",
			written(t, "filtered", all(`{"id":"c1","type":"event","event":"purchase","operator":"happened","within_days":null,"min_count":2,"category":"ayakkabı"}`), p("en az 2 ayakkabı alanlara", "c1")), []string{AssumedWindow}},
		"a cart and no buying": {"son 20 günde sepete ekleyip almayanlara",
			written(t, "filtered", all(cart, strings.Replace(notSoon, "null", "20", 1)), p("son 20 günde sepete ekleyip almayanlara", "c5", "c4")), []string{CartPair}},
	} {
		r, faults := check(c.a, c.brief)
		if len(faults) > 0 {
			t.Errorf("%s: %v", what, faults)
			continue
		}
		if !slices.Equal(kinds(r.Warnings), c.want) {
			t.Errorf("%s: %+v, want %v", what, r.Warnings, c.want)
		}
		for _, w := range r.Warnings {
			if words := saying[what]; words != "" && !strings.Contains(w.Text, words) {
				t.Errorf("%s: it says %q, want %q in it", what, w.Text, words)
			}
			if w.Text == "" {
				t.Errorf("%s: a warning of the kind %s without words", what, w.Kind)
			}
		}
	}
}

// Who gets the message, called a part of the offer, the tone or the channel. A
// city, a tier or "VIP" stops the campaign when the rule is about others.
// Anything else that may name people is told.
func TestPeopleCalledSomethingElse(t *testing.T) {
	const stops, told = "stops", "told"
	konya := []segment.Condition{{ID: "c1", Type: segment.Attribute, Field: "city", Operator: segment.In, Values: []string{"Konya"}}}
	for _, c := range []struct {
		role, text string
		want       string
	}{
		{RoleOffer, "VIP üyelere %20 indirim", stops},
		{RoleTone, "VIP ÜYELERİMİZE samimi bir dille", stops},
		{RoleOffer, "VIP’lere kahve", stops},
		{RoleOffer, "VIP'leri davet edelim", stops},
		{RoleOffer, "“VIP” üyelere %20", stops},
		{RoleOffer, "'VIP' üyelere %20", stops},
		{RoleOffer, "“VIP”lere %20", stops},
		{RoleOffer, "gold üyelere %20, kod GOLD", stops},
		{RoleOffer, "gold üyelere %20", stops},
		{RoleOffer, "gold uyelere %20", stops},
		{RoleOffer, "altın üyelerimize %20", stops},
		{RoleOffer, "gold'lara %20", stops},
		{RoleOffer, "sadece gold üyelere özel %20", stops},
		{RoleOffer, "üyelere %10, gold üyelere %20 indirim", stops},
		{RoleOffer, "Bursa'dakiler hariç", stops},
		{RoleOffer, "Ankaradakilere kahve", stops},
		{RoleOffer, "İzmir'deki müşterilere kargo bedava", stops},
		{RoleOffer, "Bursa'daki tüm müşterilere kargo bedava", stops},
		{RoleOffer, "Bursa'daki herkese kargo bedava", stops},
		{RoleOffer, "Kayseri müşterilerimize %20", stops},
		{RoleOffer, "Bursalı müşterilerimize %20", stops},
		{RoleOffer, "Bursalılara %20", stops},
		{RoleOffer, "Ankara'da değerli müşterilerimize %10", stops},
		{RoleOffer, "Konya'daki gold üyelere %20", stops},
		{RoleOffer, "Konya'daki VIP üyelere %20", stops},
		{RoleOffer, "Bursa'daki, Ankara'daki üyelere %20", stops},
		{RoleOffer, "Bursa, Konya'dakilere %20", told}, // everybody of the rule is in it
		// The people of the rule, in the same words or others.
		{RoleOffer, "Konya'dakilere özel açılış indirimi", ""},
		{RoleOffer, "sadece Konyadaki üyelere özel %20", ""},
		{RoleOffer, "tüm Konyalı müşterilerimize %20", ""},
		{RoleOffer, "tüm Konyalılara %20", ""},
		{RoleOffer, "Konya'daki herkese %20", ""},
		{RoleOffer, "Konya'daki tüm müşterilere %20", ""},
		{RoleOffer, "üyelere özel %20 indirim", ""},
		{RoleOffer, "abonelere ve üyelere özel %20", ""},
		{RoleOffer, "sadece üyelere özel %20", ""},
		{RoleOffer, "değerli müşterilerimize %20", ""},
		{RoleOffer, "müşterilerimize kargo bedava, üyelerimize %10", ""},
		{RoleTone, "Sayın müşterilerimiz diye başlasın", ""},
		{RoleTone, "“Değerli müşterilerimiz” diye başlasın", ""},
		{RoleTone, "Esprili, müşterilerimizi gülümseten bir dil", ""},
		{RoleTone, "Samimi ve eğlenceli, üyelerimize değer verdiğimizi hissettiren", ""},
		{RoleChannel, "SMS ile müşterilerimize", ""},
		{RoleChannel, "SMS ile değerli müşterilerimize", ""},
		{RoleOffer, "yeni koleksiyon için müşterilerimize", ""},
		{RoleOffer, "%20 müşterilerimize", ""},
		// Perhaps others. Going on without such a phrase would take the
		// condition of an offer away.
		{RoleOffer, "30 yaş üstü müşterilere %20", told},
		{RoleOffer, "30 yaş altındaki üyelere %20", told}, // not altın
		{RoleOffer, "25 yaşındakilere %20", told},
		{RoleOffer, "öğrenci kullanıcılarımıza %10", told},
		{RoleOffer, "yeni uyelere özel %10", told},
		{RoleOffer, "üyelere kahve, yeni üyelere çay", told},
		{RoleOffer, "Konya'dakilere %10, yeni üyelere %20", told},
		{RoleOffer, "kadın Konyalı üyelere çiçek", told},
		{RoleOffer, "30 yaş üstü Konyalılara %20", told},
		{RoleOffer, "kadın Konya'dakilere çiçek", told},
		{RoleOffer, "Bursa'daki kadın üyelere çiçek", told}, // not right in front of them
		{RoleOffer, "Konya ve Bursa'daki üyelere %20", told},
		{RoleOffer, "doğum günü olan müşterilere %20", told},
		{RoleOffer, "siparişini tamamlayan müşterilere kargo bedava", told},
		{RoleOffer, "5.000 TL harcayan müşterilere kargo bedava", told},
		{RoleOffer, "yeni koleksiyonu müşterilerimize tanıtalım", told},
		{RoleTone, "samimi bir dille müşterilerimize", told},
		{RoleOffer, "Bursa'daki mağazamızda müşterilerimize kahve", told},
		{RoleOffer, "yeni mağazamız Bursa'da, üyelerimize kahve", told},
		{RoleOffer, "yeni mağazamız Bursa'da", told},
		{RoleOffer, "Konyalı üyelere %10, Bursa'da, üyelerimize kahve", told},
		{RoleOffer, "VIP", told},
		{RoleOffer, "“GOLD” koduyla %20", told}, // a code of that name, too
		{RoleOffer, "kod: GOLD, üyelere özel", told},
		{RoleOffer, "gold üyeye özel %20", told},
		{RoleOffer, "VIP'e özel %20", told},
		{RoleOffer, "Bursa'da oturanlara kargo bedava", told},
		{RoleOffer, "tüm müşterilere %20", told},
		{RoleChannel, "e-posta ile herkese", told},
		// Something else that sounds like people.
		{RoleOffer, "tüm ürünlere %20 indirim, yazlıklara %30", ""},
		{RoleOffer, "3 ay ücretsiz abonelik, ücretsiz üyelik, kişiye özel %10", ""},
		{RoleOffer, "TV'lerde %15, iPhone'lara %10, %50'lere varan, sepetindekilere %10, takılara %5", ""},
		{RoleOffer, "altınlarda, gümüşlerde %20", ""},
		{RoleTone, "marka standartlarımıza uygun, 90'lar temalı, herkesin anlayacağı bir dille", ""},
		{RoleOffer, "kod HERKES10", ""},
		// Known misses, for the reader of this list.
		{RoleOffer, "podcast dinleyenlere, kadınlara, VIPlere %10", ""},
		{RoleOffer, "öğrenci", ""},
	} {
		r := Reading{
			Segment: segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: segment.All, Conditions: konya}},
			Phrases: []Phrase{{Text: "Konya'daki", Role: RoleAudience, ConditionIDs: []string{"c1"}}, {Text: c.text, Role: c.role}},
		}
		if got := map[elsewhere]string{certainly: stops, perhaps: told}[peopleIn(r, r.Phrases[1])]; got != c.want {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
}

// Whether a group is the audience is held against the rule and not against the
// words of the brief, so it does not matter how either of them says it.
func TestAGroupAndTheRule(t *testing.T) {
	const stops, told = "stops", "told"
	where := func(field, operator string, values ...string) segment.Condition {
		return segment.Condition{Type: segment.Attribute, Field: field, Operator: operator, Values: values}
	}
	tier := func(operator string, values ...string) segment.Condition {
		return where("loyalty_tier", operator, values...)
	}
	bursa, gold := where("city", segment.In, "Bursa"), tier(segment.In, "gold")
	for _, c := range []struct {
		match segment.Match
		rule  []segment.Condition
		offer string
		want  string
	}{
		{segment.All, []segment.Condition{bursa, gold}, "Bursa'daki gold üyelere özel", ""},
		{segment.All, []segment.Condition{bursa, gold}, "gold üyelere özel", ""},
		{segment.All, []segment.Condition{bursa, gold}, "silver üyelere özel", stops},
		{segment.All, []segment.Condition{bursa, gold}, "gold üyelere %10, yeni mağazamız Ankara'da, üyelerimize kahve", told},
		{segment.All, []segment.Condition{where("city", segment.In, "Bursa", "Ankara")}, "Bursa'daki, Ankara'daki üyelere kahve", told},
		{segment.All, []segment.Condition{gold}, "30 yaş üstü gold üyelere özel", told},
		{segment.All, []segment.Condition{gold}, "30 yaş altındaki üyelere özel", told},
		{segment.All, []segment.Condition{tier(segment.In, "silver")}, "gümüş üyelere kahve", ""},
		{segment.All, []segment.Condition{tier(segment.In, "silver", "gold")}, "gold üyelere kahve", stops},
		{segment.All, []segment.Condition{tier(segment.In, "silver", "gold")}, "gold ve silver üyelere kahve", told},
		{segment.All, []segment.Condition{tier(segment.In, "silver", "gold")}, "gold üyelere %10, silver üyelere %20", told},
		{segment.All, []segment.Condition{tier(segment.NotIn, "gold")}, "gold üyelere kahve", stops},
		{segment.Any, []segment.Condition{bursa, gold}, "gold üyelere kahve", stops},
		{segment.Any, []segment.Condition{bursa, gold}, "Bursa'daki veya gold üyelere kahve", told},
		// Side by side they are the gold ones of Bursa, and the rule takes more.
		{segment.Any, []segment.Condition{bursa, gold}, "Bursa'daki gold üyelere kahve", stops},
		{segment.Any, []segment.Condition{bursa, gold}, "Bursa'daki tüm gold üyelere kahve", stops},
		{segment.Any, []segment.Condition{bursa, gold}, "Bursa'daki, gold üyelere kahve", told},
		{segment.Any, []segment.Condition{where("city", segment.In, "Bursa", "Ankara")}, "Bursa Ankara'daki üyelere kahve", told},
		{segment.Any, []segment.Condition{bursa, gold}, "Bursa'daki, gold ve VIP üyelere kahve", stops},
		{segment.Any, []segment.Condition{gold}, "gold üyelere kahve", ""},
		{segment.Any, []segment.Condition{gold}, "gold ve VIP üyelere kahve", stops},
		{segment.All, []segment.Condition{where("city", segment.In, "Eskişehir")}, "Eskişehirlilere kahve", ""},
		{segment.All, nil, "gold üyelere kahve", stops},
	} {
		s := segment.Segment{Scope: segment.Filtered}
		if c.rule != nil {
			s.Rule = &segment.Rule{Match: c.match, Conditions: c.rule}
		}
		if got := map[elsewhere]string{certainly: stops, perhaps: told}[peopleIn(Reading{Segment: s}, Phrase{Text: c.offer, Role: RoleOffer})]; got != c.want {
			t.Errorf("%s %+v with %q: %q, want %q", c.match, c.rule, c.offer, got, c.want)
		}
	}
}

// What becomes of such a phrase in a whole reading.
func TestAReadingWithPeopleInTheOffer(t *testing.T) {
	as := func(role, text string) Phrase { return Phrase{Text: text, Role: role} }
	a := written(t, "filtered", all(konya), p("Konya'daki", "c1"), as(RoleOffer, "VIP üyelere %20"), as(RoleTone, "gold üyelere samimi"), as(RoleOffer, "yeni üyelere kahve"))
	a.Offer.Discount = "%20"
	r, faults := check(a, "Konya'daki VIP üyelere %20, gold üyelere samimi, yeni üyelere kahve")
	open := Open(r.Phrases, r.Segment)
	if len(faults) != 0 || outcome(r) != NeedsDecision || len(open) != 2 || !strings.Contains(open[0].Note, "teklif sayılmıştı") || !strings.Contains(open[0].Note, "teklifteki indirim kalır") ||
		!strings.Contains(open[1].Note, "dil sayılmıştı") || strings.Contains(open[1].Note, "indirim") {
		t.Errorf("two groups of the catalogue: %+v, %v", open, faults)
	}
	if !slices.Equal(kinds(r.Warnings), []string{PeopleElsewhere}) || r.Warnings[0].Value != "yeni üyelere kahve" || !strings.Contains(r.Warnings[0].Text, "teklif sayıldı. Kime gideceğini söylüyorsa") {
		t.Errorf("a group of other words: %+v", r.Warnings)
	}
	// Who goes on without the phrases has answered, and the other one stays told.
	for _, i := range []int{1, 2} {
		var ok bool
		if r, ok = Drop(r, i); !ok {
			t.Fatalf("phrase %d waits for nothing", i)
		}
	}
	if outcome(r) != Ready || r.Segment.Rule == nil || len(r.Warnings) != 1 {
		t.Errorf("without the phrases: %+v", r)
	}
	// The audience is everybody, and the offer says so again.
	a = written(t, "everyone", "null", p("Bütün müşterilere", EveryoneID), as(RoleOffer, "herkese %10"), as(RoleOffer, "tüm üyelere kahve"), as(RoleOffer, "VIP üyelere çay"))
	if r, faults := check(a, "Bütün müşterilere herkese %10, tüm üyelere kahve, VIP üyelere çay"); len(faults) != 0 || len(Open(r.Phrases, r.Segment)) != 1 || r.Phrases[3].Verdict != Unclear || slices.Contains(kinds(r.Warnings), PeopleElsewhere) {
		t.Errorf("everybody, said twice: %+v, %+v, %v", r.Phrases, r.Warnings, faults)
	}
	a = written(t, "everyone", "null", p("Müşterilerimize", EveryoneID), as(RoleOffer, "herkese %10"))
	if r, faults := check(a, "Müşterilerimize herkese %10"); len(faults) != 0 || outcome(r) != Ready {
		t.Errorf("everybody, in two words: %+v, %v", r.Phrases, faults)
	}
	// Called nothing at all, it is told as before and not asked about.
	a = written(t, "filtered", all(konya), p("Konya'daki", "c1"), as(RoleOther, "VIP üyelere"))
	if r, faults := check(a, "Konya'daki VIP üyelere"); len(faults) != 0 || outcome(r) != Ready || !slices.Equal(kinds(r.Warnings), []string{OtherText}) {
		t.Errorf("a phrase of no role: %+v, %v", r, faults)
	}
}

// The correction may not turn a group of people into something else.
func TestACorrectionThatCallsPeopleAnOffer(t *testing.T) {
	const brief = "Konya'daki VIP üyelere %20 indirim"
	first := written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("VIP üyelere"), Phrase{Text: "%20 indirim", Role: RoleOffer})
	second := written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "VIP üyelere", Role: RoleOffer}, Phrase{Text: "%20 indirim", Role: RoleOffer})
	result, _, _, err := understand(t, brief, text(t, first), text(t, second))
	if err != nil || result.Outcome == Ready {
		t.Errorf("%+v, %v", result, err)
	}
}
