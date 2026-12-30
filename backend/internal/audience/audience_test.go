package audience

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// written is an answer as the model writes it, built from the parts a test
// is about.
func written(t *testing.T, scope, rule string, phrases ...Phrase) answer {
	t.Helper()
	for i := range phrases {
		if phrases[i].Verdict == "" {
			phrases[i].Verdict = Mapped
		}
		if phrases[i].Role == "" {
			phrases[i].Role = RoleAudience
		}
		if phrases[i].ConditionIDs == nil {
			phrases[i].ConditionIDs = []string{}
		}
	}
	criteria, err := json.Marshal(phrases)
	if err != nil {
		t.Fatal(err)
	}
	a, err := decode(`{"criteria":` + string(criteria) + `,"scope":"` + scope + `","rule":` + rule + `,"channels":["email","sms"],"offer":{"discount":null,"code":null,"ends":null}}`)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func all(conditions ...string) string {
	return `{"match":"all","conditions":[` + strings.Join(conditions, ",") + `]}`
}

const (
	konya   = `{"id":"c1","type":"attribute","field":"city","operator":"in","values":["Konya"]}`
	silver  = `{"id":"c2","type":"attribute","field":"loyalty_tier","operator":"in","values":["silver"]}`
	bought  = `{"id":"c3","type":"event","event":"purchase","operator":"happened","within_days":20,"min_count":3,"category":null}`
	notSoon = `{"id":"c4","type":"event","event":"purchase","operator":"not_happened","within_days":null,"min_count":null,"category":null}`
)

func p(text string, ids ...string) Phrase { return Phrase{Text: text, ConditionIDs: ids} }

func codesOf(faults []Fault) []string {
	var out []string
	for _, f := range faults {
		out = append(out, f.Code)
	}
	return out
}

func kinds(warnings []Warning) []string {
	var out []string
	for _, w := range warnings {
		out = append(out, w.Kind)
	}
	return out
}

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
		"SMS ile TL değil, LED ekran":        nil,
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

func TestTheNumbersOfAPhrase(t *testing.T) {
	for phrase, want := range map[string][]int64{
		"son 30 günde":             {30},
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
		"1.500,75 TL":                                       {1500},
	} {
		if got := slices.Sorted(maps.Keys(numbers(phrase))); !slices.Equal(got, want) {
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

// Who gets the message, called a part of something else: the rule would go to
// everybody it leaves. A person is asked, as with any other phrase that has no
// condition, and the phrase leaves the text when they go on without it.
func TestPeopleCalledSomethingElse(t *testing.T) {
	as := func(role, text string) Phrase { return Phrase{Text: text, Role: role} }
	for _, c := range []struct {
		brief string
		put   []Phrase
		open  string
	}{
		{"Konya'daki VIP üyelere %20 indirim", []Phrase{as(RoleOffer, "VIP üyelere"), as(RoleOffer, "%20 indirim")}, "VIP üyelere"},
		{"Konya'daki VIP üyelere %20 indirim", []Phrase{as(RoleOffer, "VIP üyelere %20 indirim")}, "VIP üyelere %20 indirim"},
		{"Konya'daki VIP üyelere %20 indirim", []Phrase{as(RoleOffer, "VIP"), as(RoleOffer, "%20 indirim")}, "VIP"},
		{"Konya'daki VIP ÜYELERİMİZE samimi bir dille", []Phrase{as(RoleTone, "VIP ÜYELERİMİZE samimi bir dille")}, "VIP ÜYELERİMİZE samimi bir dille"},
		{"Konya'daki, e-posta ile herkese", []Phrase{as(RoleChannel, "e-posta ile herkese")}, "e-posta ile herkese"},
		{"Konya'daki, Bursa'dakiler hariç", []Phrase{as(RoleOffer, "Bursa'dakiler hariç")}, "Bursa'dakiler hariç"},
		{"Konya'daki VIP’lere kahve", []Phrase{as(RoleOffer, "VIP’lere kahve")}, "VIP’lere kahve"},
		{"Konya'daki öğrenci kullanıcılarımıza %10", []Phrase{as(RoleOffer, "öğrenci kullanıcılarımıza %10")}, "öğrenci kullanıcılarımıza %10"},
		{"Konya'daki yeni üyelere özel %10", []Phrase{as(RoleOffer, "yeni üyelere özel %10")}, "yeni üyelere özel %10"},
		// The people are the ones of the rule, or are only addressed.
		{"Konya'daki üyelere özel %20 indirim", []Phrase{as(RoleOffer, "üyelere özel %20 indirim")}, ""},
		{"Konya'daki müşterilerimize kış indirimini duyuralım", []Phrase{as(RoleOffer, "müşterilerimize kış indirimini duyuralım")}, ""},
		{"Konya'daki yeni koleksiyonu müşterilerimize tanıtalım", []Phrase{as(RoleOffer, "yeni koleksiyonu müşterilerimize tanıtalım")}, ""},
		{"Konya'daki yeni koleksiyonu müşterilerimize tanıtalım", []Phrase{as(RoleOffer, "yeni koleksiyonu")}, ""},
		{"Konya'daki SMS ile müşterilere", []Phrase{as(RoleChannel, "SMS ile")}, ""},
		{"Konya'daki %20 indirim üyelere", []Phrase{as(RoleOffer, "%20 indirim")}, ""},
		// Something else that sounds like people.
		{"Konya'daki tüm ürünlere %20 indirim, yazlıklara %30", []Phrase{as(RoleOffer, "tüm ürünlere %20 indirim"), as(RoleOffer, "yazlıklara %30")}, ""},
		{"Konya'daki 3 ay ücretsiz abonelik, ücretsiz üyelik", []Phrase{as(RoleOffer, "3 ay ücretsiz abonelik"), as(RoleOffer, "ücretsiz üyelik")}, ""},
		{"Konya'daki kişiye özel %10, kişisel bir dille, kışı sıcak geçirin", []Phrase{as(RoleOffer, "kişiye özel %10"), as(RoleTone, "kişisel bir dille"), as(RoleOffer, "kışı sıcak geçirin")}, ""},
		{"Konya'daki siparişi tamamlayanlara kargo bedava", []Phrase{as(RoleOffer, "siparişi tamamlayanlara kargo bedava")}, ""},
		// Which people, in other words than one name.
		{"Konya'daki 30 yaş üstü müşterilere %20", []Phrase{as(RoleOffer, "30 yaş üstü müşterilere %20")}, "30 yaş üstü müşterilere %20"},
		{"Konya'daki, İzmir'deki müşterilere kargo bedava", []Phrase{as(RoleOffer, "İzmir'deki müşterilere kargo bedava")}, "İzmir'deki müşterilere kargo bedava"},
		{"Konya'daki en iyi müşterilerimize %20", []Phrase{as(RoleOffer, "en iyi müşterilerimize %20")}, "en iyi müşterilerimize %20"},
		{"Konya'daki geçen seneki müşterilerimize %20", []Phrase{as(RoleOffer, "geçen seneki müşterilerimize %20")}, "geçen seneki müşterilerimize %20"},
		{"Konya'daki doğum günü olan müşterilere %20", []Phrase{as(RoleOffer, "doğum günü olan müşterilere %20")}, "doğum günü olan müşterilere %20"},
		{"Konya'daki, Bursa'dakileri hariç tutalım", []Phrase{as(RoleOffer, "Bursa'dakileri hariç tutalım")}, "Bursa'dakileri hariç tutalım"},
		{"Konya'daki VIP'leri davet edelim", []Phrase{as(RoleOffer, "VIP'leri davet edelim")}, "VIP'leri davet edelim"},
		{"Konya'daki, Kayseri müşterilerimize %20", []Phrase{as(RoleOffer, "Kayseri müşterilerimize %20")}, "Kayseri müşterilerimize %20"},
		{"Konya'daki tüm müşterilere %20", []Phrase{as(RoleOffer, "tüm müşterilere %20")}, "tüm müşterilere %20"},
		{"Konya'daki herkese %20", []Phrase{as(RoleOffer, "herkese %20")}, "herkese %20"},
		// The second group of a phrase.
		{"Konya'daki üyelere %10, VIP üyelere %20 indirim", []Phrase{as(RoleOffer, "üyelere %10, VIP üyelere %20 indirim")}, "üyelere %10, VIP üyelere %20 indirim"},
		{"Konya'daki müşterilerimize %20 indirim, üyelerimize kargo bedava", []Phrase{as(RoleOffer, "müşterilerimize %20 indirim, üyelerimize kargo bedava")}, ""},
		{"Konya'daki müşterilerimize kargo bedava, üyelerimize %10", []Phrase{as(RoleOffer, "müşterilerimize kargo bedava, üyelerimize %10")}, ""},
		// The group of the rule, with other words around it.
		{"Konya'daki, Konya'dakilere özel açılış indirimi", []Phrase{as(RoleOffer, "Konya'dakilere özel açılış indirimi")}, ""},
		{"Konya'daki, sadece Konyadaki üyelere özel %20", []Phrase{as(RoleOffer, "sadece Konyadaki üyelere özel %20")}, ""},
		{"Konya'daki sadece üyelere özel %20", []Phrase{as(RoleOffer, "sadece üyelere özel %20")}, ""},
		{"Konya'daki değerli müşterilerimize %20", []Phrase{as(RoleOffer, "değerli müşterilerimize %20")}, ""},
		// Only addressed, behind a means, a time or an amount.
		{"Konya'daki SMS ile müşterilerimize", []Phrase{as(RoleChannel, "SMS ile müşterilerimize")}, ""},
		{"Konya'daki SMS ile değerli müşterilerimize", []Phrase{as(RoleChannel, "SMS ile değerli müşterilerimize")}, ""},
		{"Konya'daki. Sayın müşterilerimiz diye başlasın", []Phrase{as(RoleTone, "Sayın müşterilerimiz diye başlasın")}, ""},
		{"Konya'daki yılbaşında değerli müşterilerimize %20", []Phrase{as(RoleOffer, "yılbaşında değerli müşterilerimize %20")}, ""},
		{"Konya'daki yılbaşında müşterilerimize %20", []Phrase{as(RoleOffer, "yılbaşında müşterilerimize %20")}, ""},
		{"Konya'daki 31 Aralık'a kadar üyelerimize %20", []Phrase{as(RoleOffer, "31 Aralık'a kadar üyelerimize %20")}, ""},
		{"Konya'daki montlarda %20 indirim müşterilerimizi bekliyor", []Phrase{as(RoleOffer, "montlarda %20 indirim müşterilerimizi bekliyor")}, ""},
		// Goods, numbers and codes that end or begin like people.
		{"Konya'daki TV'lerde %15, iPhone'lara %10, %50'lere varan", []Phrase{as(RoleOffer, "TV'lerde %15"), as(RoleOffer, "iPhone'lara %10"), as(RoleOffer, "%50'lere varan")}, ""},
		{"Konya'daki 90'lar temalı, sepetindekilere %10", []Phrase{as(RoleTone, "90'lar temalı"), as(RoleOffer, "sepetindekilere %10")}, ""},
		{"Konya'daki kod HERKES10, herkesin anlayacağı bir dille", []Phrase{as(RoleOffer, "kod HERKES10"), as(RoleTone, "herkesin anlayacağı bir dille")}, ""},
	} {
		a := written(t, "filtered", all(konya), append([]Phrase{p("Konya'daki", "c1")}, c.put...)...)
		a.Offer.Discount = "%20"
		r, faults := check(a, c.brief)
		var open []string
		for _, o := range Open(r.Phrases, r.Segment) {
			open = append(open, o.Text)
			if !strings.Contains(o.Note, "kime gideceğini söylüyor") || strings.Contains(o.Note, "teklifteki indirim kalır") != (o.Role == RoleOffer) {
				t.Errorf("%q: the note of %q is %q", c.brief, o.Text, o.Note)
			}
		}
		if got := strings.Join(open, ", "); len(faults) != 0 || got != c.open {
			t.Errorf("%q: %v, open %q, want %q", c.brief, faults, got, c.open)
		}
	}

	// The group stands in a phrase about the audience as well.
	a := written(t, "filtered", all(konya, silver), p("Konya'daki", "c1"), p("silver üyelere", "c2"), as(RoleOffer, "silver üyelere özel %20"))
	if r, faults := check(a, "Konya'daki silver üyelere, silver üyelere özel %20"); len(faults) != 0 || outcome(r) != Ready {
		t.Errorf("a group that the rule has: %+v, %v", r, faults)
	}
	// A group that is a part of the audience is not the audience.
	of := func(id, text string) Phrase {
		return Phrase{Text: text, Role: RoleAudience, ConditionIDs: []string{id}}
	}
	either := func(match segment.Match, put ...Phrase) string {
		r := Reading{Segment: segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: match, Conditions: []segment.Condition{{ID: "c1"}, {ID: "c2"}, {ID: "c3", Operator: segment.NotIn}, {ID: "c4", Operator: segment.In, Values: []string{"Ankara", "İzmir"}}, {ID: "c5", Operator: segment.In, Values: []string{"silver", "gold"}}}}}, Phrases: put}
		var brief, out []string
		for _, q := range put {
			brief = append(brief, q.Text)
		}
		for i, elsewhere := range peopleElsewhere(r, strings.Join(brief, ". ")) {
			if elsewhere {
				out = append(out, put[i].Text)
			}
		}
		return strings.Join(out, ", ")
	}
	for _, c := range []struct {
		match segment.Match
		put   []Phrase
		open  string
	}{
		{segment.All, []Phrase{as(RoleAudience, "Bursa'daki"), as(RoleAudience, "gold üyelere"), as(RoleOffer, "Bursa'daki gold üyelere özel")}, ""},
		{segment.Any, []Phrase{as(RoleAudience, "Bursa'daki"), as(RoleAudience, "gold üyelere"), as(RoleOffer, "Bursa'daki veya gold üyelere özel")}, ""},
		{segment.Any, []Phrase{as(RoleAudience, "Bursa'daki"), as(RoleAudience, "gold üyelere"), as(RoleOffer, "gold üyelere kahve")}, "gold üyelere kahve"},
		{segment.All, []Phrase{as(RoleAudience, "Silver ve gold üyelere"), as(RoleOffer, "gold üyelere kahve")}, "gold üyelere kahve"},
		{segment.All, []Phrase{as(RoleAudience, "Silver ve gold üyelere"), as(RoleOffer, "gold ve silver üyelere kahve")}, ""},
		{segment.All, []Phrase{as(RoleAudience, "Bursa'daki, Ankara'daki üyelere"), as(RoleOffer, "Bursa'dakilere kahve")}, "Bursa'dakilere kahve"},
		{segment.All, []Phrase{as(RoleAudience, "Silver ile gold üyelere"), as(RoleOffer, "gold üyelere kahve")}, "gold üyelere kahve"},
		{segment.All, []Phrase{as(RoleAudience, "Gold hariç tüm üyelere"), as(RoleOffer, "gold üyelere %20 indirim")}, "gold üyelere %20 indirim"},
		{segment.All, []Phrase{as(RoleAudience, "Gold hariç tüm üyelere"), as(RoleOffer, "gold hariç tüm üyelere kahve")}, ""},
		{segment.All, []Phrase{of("c3", "Gold üyelerden başka herkese"), as(RoleOffer, "gold üyelere çay")}, "gold üyelere çay"},
		{segment.All, []Phrase{of("c4", "Ankara'daki üyelere"), of("c4", "İzmir'deki üyelere"), as(RoleOffer, "Ankara'dakilere kahve")}, "Ankara'dakilere kahve"},
		{segment.All, []Phrase{of("c4", "Ankara'daki üyelere"), of("c4", "İzmir'deki üyelere"), as(RoleOffer, "Ankara'daki ve İzmir'deki üyelere kahve")}, ""},
		{segment.All, []Phrase{of("c4", "Ankara'daki"), of("c4", "İzmir'deki"), of("c5", "silver"), of("c5", "gold üyelere"), as(RoleOffer, "Ankara'daki ve İzmir'deki üyelere kahve")}, ""},
		{segment.All, []Phrase{of("c4", "Ankara'daki"), of("c4", "İzmir'deki"), of("c5", "silver"), of("c5", "gold üyelere"), as(RoleOffer, "Ankara'daki gold üyelere kahve")}, "Ankara'daki gold üyelere kahve"},
		{segment.All, []Phrase{of("c1", "son 30 günde"), of("c1", "alışveriş yapan üyelere"), as(RoleOffer, "alışveriş yapan üyelere kahve")}, ""},
		{segment.All, []Phrase{as(RoleAudience, "Eskişehir'deki müşterilere"), as(RoleOffer, "eski müşterilere kahve")}, "eski müşterilere kahve"},
	} {
		if got := either(c.match, c.put...); got != c.open {
			t.Errorf("%s of %q and %q, with %q: open %q, want %q", c.match, c.put[0].Text, c.put[1].Text, c.put[len(c.put)-1].Text, got, c.open)
		}
	}
	// The audience is everybody, and the offer says so again.
	a = written(t, "everyone", "null", p("Bütün müşterilere", EveryoneID), as(RoleOffer, "herkese %10"), as(RoleOffer, "tüm üyelere kahve"), as(RoleOffer, "VIP üyelere çay"))
	if r, faults := check(a, "Bütün müşterilere herkese %10, tüm üyelere kahve, VIP üyelere çay"); len(faults) != 0 || len(Open(r.Phrases, r.Segment)) != 1 || r.Phrases[3].Verdict != Unclear {
		t.Errorf("everybody, said twice: %+v, %v", r.Phrases, faults)
	}
	// Called nothing at all, it is told as before and not asked about.
	a = written(t, "filtered", all(konya), p("Konya'daki", "c1"), as(RoleOther, "VIP üyelere"))
	if r, faults := check(a, "Konya'daki VIP üyelere"); len(faults) != 0 || outcome(r) != Ready || !slices.Equal(kinds(r.Warnings), []string{OtherText}) {
		t.Errorf("a phrase of no role: %+v, %v", r, faults)
	}
	// Who goes on without the phrase has answered: nothing is left of it.
	a = written(t, "filtered", all(konya), p("Konya'daki", "c1"), as(RoleOffer, "VIP üyelere"))
	r, _ := check(a, "Konya'daki VIP üyelere")
	if after, ok := Drop(r, 1); !ok || outcome(after) != Ready || len(after.Warnings) != 0 || after.Segment.Rule == nil {
		t.Errorf("without the phrase: %+v, %v", after, ok)
	}
}

// An offer that names the audience in the very words of the brief names nobody
// else, whatever the words are.
func TestTheAudienceSaidTwice(t *testing.T) {
	for _, text := range []string{"30 yaş üstü müşterilere", "Gold hariç tüm üyelere", "Silver ve gold üyelere", "Bursa'daki, Ankara'daki üyelere", "Kayseri müşterilerine", "Bursa'dakilere", "VIP'lere", "herkese", "tüm müşterilere", "İzmir'deki podcast dinleyen müşterilere", "son 30 günde alışveriş yapan üyelerimize", "doğum günü olan müşterilere"} {
		for _, match := range []segment.Match{segment.All, segment.Any} {
			r := Reading{
				Segment: segment.Segment{Scope: segment.Filtered, Rule: &segment.Rule{Match: match, Conditions: []segment.Condition{{ID: "c1", Operator: segment.NotIn}, {ID: "c2"}}}},
				Phrases: []Phrase{{Text: text, Role: RoleAudience, ConditionIDs: []string{"c1", "c2"}}, {Text: text + " özel %20", Role: RoleOffer}},
			}
			if out := peopleElsewhere(r, text+". "+text+" özel %20"); out[1] {
				t.Errorf("%s: %q is asked about", match, text)
			}
		}
	}
}

// The correction may not turn a phrase about people into something else.
func TestACorrectionThatCallsPeopleAnOffer(t *testing.T) {
	const brief = "Konya'daki VIP üyelere %20 indirim"
	first := written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("VIP üyelere"), Phrase{Text: "%20 indirim", Role: RoleOffer})
	second := written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "VIP üyelere", Role: RoleOffer}, Phrase{Text: "%20 indirim", Role: RoleOffer})
	result, _, _, err := understand(t, brief, text(t, first), text(t, second))
	if err != nil || result.Outcome == Ready {
		t.Errorf("%+v, %v", result, err)
	}
}
