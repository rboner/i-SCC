package audience

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// warnings are the checks 6 to 9: what a person should have seen, and what
// is no reason to stop.
func warnings(r Reading, brief string) []Warning {
	out := slices.Concat(aboutText(r, brief), aboutOffer(r, brief))
	if r.Segment.Rule == nil {
		return out
	}
	for _, c := range r.Segment.Rule.Conditions {
		out = append(out, aboutNumbers(r, c)...)
	}
	// 9. Two events that look like an abandoned cart and are not one.
	if days := segment.CartPairDays(r.Segment.Rule); days > 0 {
		out = append(out, cartPair(days))
	}
	return out
}

// aboutText is check 6: what no phrase takes, and what was taken as something
// else.
func aboutText(r Reading, brief string) []Warning {
	var out []Warning
	var every []string
	for _, p := range r.Phrases {
		every = append(every, p.Text)
	}
	for _, stretch := range unused(brief, every) {
		out = append(out, Warning{Kind: UnusedText, Value: stretch, Text: fmt.Sprintf("Brief'in bu parçası kullanılmadı: “%s”", stretch)})
	}
	for _, p := range r.Phrases {
		if p.Role == RoleOther {
			out = append(out, Warning{Kind: OtherText, Value: p.Text, Text: fmt.Sprintf("Bu ifade kitle, teklif, ton ya da kanal sayılmadı: “%s”", p.Text)})
		}
	}
	return out
}

// aboutOffer is check 7: the offer against the brief. A value that stands only
// inside a phrase about the audience says who gets the message, not what is
// offered.
func aboutOffer(r Reading, brief string) []Warning {
	var out []Warning
	offered := OfferValues(r.Offer)
	said := aboutNobody(r, brief)
	for _, value := range offers(said) {
		if !Holds(offered, value) {
			out = append(out, Warning{Kind: OfferMissing, Value: value, Text: fmt.Sprintf("Brief'te geçiyor ama teklifte yok: %s", value)})
		}
	}
	// The last day, and a discount without a number such as free shipping,
	// have no value to compare. They are copied from the brief, so they
	// stand in it.
	inBrief := offers(said)
	invented := func(value string) { out = append(out, madeUp(value)) }
	if words := added(r.Offer.Discount, said); len(words) > 0 && len(offers(r.Offer.Discount)) > 0 {
		invented(strings.Join(words, " "))
	}
	for _, value := range offered {
		// What a code looks like is only guessed in a brief, so it is looked for.
		// "500 TL" is not: it would stand in "1.500 TL".
		if !Holds(inBrief, value) && (value != strings.TrimSpace(r.Offer.Code) || !StandsIn(said, value)) {
			invented(value)
		}
	}
	if ends := r.Offer.Ends; ends != "" && !beginsIn(said, ends) {
		invented(ends)
	}
	if discount := r.Offer.Discount; discount != "" && len(OfferValues(Offer{Discount: discount})) == 0 && !beginsIn(said, discount) {
		invented(discount)
	}
	return out
}

func madeUp(value string) Warning {
	return Warning{Kind: OfferInvented, Value: value, Text: fmt.Sprintf("Teklifte var ama brief'te geçmiyor: %s", value)}
}

// aboutNobody is a brief without its phrases about the audience.
func aboutNobody(r Reading, brief string) string {
	var audience []string
	for _, p := range r.Phrases {
		if p.Role == RoleAudience {
			audience = append(audience, p.Text)
		}
	}
	return outside(brief, audience)
}

// aboutNumbers is check 8: the numbers of a condition stand in one of its
// phrases.
func aboutNumbers(r Reading, c segment.Condition) []Warning {
	var out []Warning
	inWords := func(n int64) bool {
		return slices.ContainsFunc(r.Phrases, func(p Phrase) bool {
			if p.Role != RoleAudience || !slices.Contains(p.ConditionIDs, c.ID) {
				return false
			}
			// "Older than 40" is "at least 41", and it is not "more than 41".
			if c.Field == segment.LifetimeSpend || c.Operator == segment.MoreThan || c.Operator == segment.LessThan {
				said, _ := numbers(p.Text)
				return said[n]
			}
			return wholeNumbers(p.Text)[n]
		})
	}
	assumed := func(what string, n int64) {
		if !inWords(n) {
			out = append(out, Warning{Kind: AssumedNumber, ConditionID: c.ID, Value: fmt.Sprint(n),
				Text: fmt.Sprintf("Sistem varsaydı, bağlı ifadede yok: %s %d", what, n)})
		}
	}
	switch {
	case c.WindowAssumed:
		why := "Brief süre belirtmiyor"
		if slices.ContainsFunc(r.Phrases, func(p Phrase) bool { return slices.Contains(p.ConditionIDs, c.ID) && namesAPeriod(p.Text) }) {
			why = "Brief'teki süre kurala geçmedi"
		}
		out = append(out, Warning{Kind: AssumedWindow, ConditionID: c.ID, Value: fmt.Sprint(*c.WithinDays),
			Text: fmt.Sprintf("%s, sistem %d gün varsaydı", why, *c.WithinDays)})
	case c.WithinDays != nil:
		assumed("gün sayısı", int64(*c.WithinDays))
	}
	if c.MinCount != nil && *c.MinCount > 1 {
		assumed("adet", int64(*c.MinCount))
	}
	if c.Value != nil {
		assumed(map[string]string{segment.Age: "yaş", segment.LifetimeSpend: "tutar"}[c.Field], *c.Value)
	}
	return out
}

// outside returns a brief without the stretches that some phrases take.
func outside(brief string, phrases []string) string {
	text := spell(brief)
	taken := cover(text, phrases)
	out := slices.Clone(text.original)
	for i, at := range text.at {
		if taken[i] {
			out[at] = '.' // a mark that belongs to no value
		}
	}
	return string(out)
}

// OfferValues returns the values an offer holds: the percentages and the
// amounts in its words, and its code as it is written. What a code looks
// like is only guessed in a brief, where nothing says which word it is.
func OfferValues(o Offer) []string {
	values := offers(o.Discount + " . " + o.Ends)
	if code := strings.TrimSpace(norm.NFC.String(o.Code)); code != "" && !Holds(values, code) {
		values = append(values, code)
	}
	return values
}

// Holds says whether a value is in a list, written with small letters or
// with capitals.
func Holds(list []string, value string) bool {
	return slices.ContainsFunc(list, func(v string) bool { return plain(v) == plain(value) })
}

// StandsIn says whether a value stands in a text as words of their own.
func StandsIn(brief, value string) bool { return standsIn(brief, value, false) }

// beginsIn is StandsIn for words that may have one more ending in the text:
// "pazar günü" stands in "pazar gününe kadar", and "31 aralık" in "31 aralığa
// kadar". "Pazar" does not stand in "pazartesi", nor "ocak 3" in "ocak 31".
func beginsIn(brief, value string) bool {
	return standsIn(brief, value, true) || softenedIn(brief, value)
}

// softenedIn looks for a value whose last letter became another one in front of
// an ending that begins with a vowel, as in "kitap" and "kitabı". The other two
// letters that can do so are left out: "Mart" would stand in "Mardin".
func softenedIn(brief, value string) bool {
	text, looked := spell(strings.ToLower(brief)), spell(strings.ToLower(value))
	last := len(looked.letters) - 1
	if last < 0 {
		return false
	}
	soft, ok := map[rune]rune{'k': 'ğ', 'p': 'b'}[looked.letters[last]]
	if !ok {
		return false
	}
	looked.letters[last] = soft
	for i := text.find(looked, 0); i >= 0; i = text.find(looked, i+1) {
		end := i + len(looked.letters)
		if !text.inWord(i-1, false) && end < len(text.letters) && strings.ContainsRune("aeiouöü", text.letters[end]) {
			return true
		}
	}
	return false
}

func standsIn(brief, value string, ending bool) bool {
	text, looked := spell(strings.ToLower(brief)), spell(strings.ToLower(value))
	for i := text.find(looked, 0); i >= 0; i = text.find(looked, i+1) {
		end := i + len(looked.letters)
		if !text.inWord(i-1, !ending) && (!text.inWord(end, true) || ending && !anotherWord(looked.letters, text.letters[end:])) {
			return true
		}
	}
	return false
}

// inWord says whether a place of a text is part of a word or of a number. A dash
// is part of a code, "KIS-20", and stands between two days, "20-31 Aralık".
func (s spelled) inWord(i int, dash bool) bool {
	return i >= 0 && i < len(s.letters) && (unicode.IsLetter(s.letters[i]) || unicode.IsDigit(s.letters[i]) || dash && (s.letters[i] == '-' || s.letters[i] == '_'))
}

// anotherWord says whether what follows a value makes another day or another
// word of it: one more digit, or the rest of a longer word. "Pazar" is in
// "pazara", "pazarki" and "pazar-kaçırmayın", and not in "pazartesi" or
// "pazarlama". The endings of a Turkish word are too many to list, and the
// words that begin with the name of a day or a month are few.
func anotherWord(value, after []rune) bool {
	if unicode.IsDigit(after[0]) {
		return true
	}
	begins, goesOn := plain(string(value)), plain(string(after))
	return slices.ContainsFunc(longerWords, func(w [2]string) bool {
		return strings.HasSuffix(begins, plain(w[0])) && strings.HasPrefix(goesOn, plain(w[1]))
	})
}

// longerWords are the words that begin with the name of a day or a month: the
// name, and how the word goes on.
var longerWords = [][2]string{
	{"pazar", "tesi"}, {"pazar", "lık"}, {"pazar", "lığ"}, {"pazar", "cı"}, {"pazar", "yer"},
	// "Pazarlama", "pazarladığımız", "pazarlıyoruz", and not "pazarları".
	{"pazar", "lad"}, {"pazar", "lam"}, {"pazar", "lan"}, {"pazar", "las"}, {"pazar", "lat"}, {"pazar", "lay"}, {"pazar", "lıy"},
	{"cuma", "rtesi"}, {"salı", "ncak"}, {"ocak", "baş"}, {"kasım", "pa"}, {"aralık", "sız"}, {"aralık", "lı"},
	{"ocak", "lı"}, // "4 ocaklı"
}

func cartPair(days int) Warning {
	return Warning{Kind: CartPair, Text: "“Sepete ekledi” ile “satın almadı” birlikte: sepeti terk edenlerden farklı kişileri seçer. " +
		fmt.Sprintf("Son %d günde alışveriş yapıp sonra sepetini yeniden dolduran müşteri bu kuralda yok.", days)}
}

// Mentioned says whether words stand in a text, where they may have one more
// ending: "ücretsiz kargo" is mentioned in "ücretsiz kargoyla".
func Mentioned(text, words string) bool { return beginsIn(text, words) }
