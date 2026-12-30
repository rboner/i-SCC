package audience

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// A number as a brief writes it: "10.000", "9.999,50", "20", "12,5".
const number = `(\d{1,3}(?:\.\d{3})+|\d+)(?:,(\d+))?`

var (
	percentBefore = regexp.MustCompile(`(?i)(?:%\s*|\byüzde\s+)` + number)
	percentAfter  = regexp.MustCompile(number + `\s*%`)
	liraAfter     = regexp.MustCompile(`(?i)` + number + `\s*(?:tl|₺|lira|try)`)
	liraBefore    = regexp.MustCompile(`₺\s*` + number)
	anyNumber     = regexp.MustCompile(number)
)

// amount writes a number the regular expressions found in one form: no
// separator of thousands, and a point before the decimals that count.
func amount(whole, decimals string) string {
	whole = strings.TrimLeft(strings.ReplaceAll(whole, ".", ""), "0")
	if whole == "" {
		whole = "0"
	}
	if decimals = strings.TrimRight(decimals, "0"); decimals != "" {
		return whole + "." + decimals
	}
	return whole
}

// offers returns the values in a text that can belong to an offer, each in
// one form: "%30", "yüzde 30" and "30%" are the same, and so are "500 TL"
// and "₺500". They come in the order in which they stand.
func offers(text string) []string {
	text = norm.NFC.String(text)
	var out []string
	seen := map[string]bool{}
	add := func(value string) {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	for _, form := range []*regexp.Regexp{percentBefore, percentAfter} {
		for _, m := range form.FindAllStringSubmatch(text, -1) {
			add("%" + amount(m[1], m[2]))
		}
	}
	for _, form := range []*regexp.Regexp{liraAfter, liraBefore} {
		for _, m := range form.FindAllStringSubmatch(text, -1) {
			add(amount(m[1], m[2]) + " TL")
		}
	}
	for _, code := range codes(text) {
		add(code)
	}
	return out
}

// codes returns the words of a text that look like the code of an offer:
// capital letters followed by a number, or any word in capitals that comes
// right after the word "kod".
func codes(text string) []string {
	var out []string
	announced := false
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		capitals, digits, other := 0, 0, 0
		for _, r := range w {
			switch {
			case unicode.IsUpper(r) && digits == 0:
				capitals++
			case unicode.IsUpper(r):
			case unicode.IsDigit(r):
				digits++
			default:
				other++
			}
		}
		switch {
		case other == 0 && capitals >= 2 && digits > 0, other == 0 && announced && capitals >= 2:
			out = append(out, w)
			announced = false
		default:
			switch plain(w) {
			case "kod", "kodu", "kodumuz", "kodla", "koduyla", "kuponu", "kupon":
				announced = true
			case "indirim": // "kodu ... indirim" is still about the code
			default:
				announced = false
			}
		}
	}
	return out
}

// The words for numbers, and for lengths of time in days.
var (
	units = map[string]int64{"bir": 1, "iki": 2, "üç": 3, "dört": 4, "beş": 5, "altı": 6, "yedi": 7, "sekiz": 8, "dokuz": 9}
	tens  = map[string]int64{"on": 10, "yirmi": 20, "otuz": 30, "kırk": 40, "elli": 50, "altmış": 60, "yetmiş": 70, "seksen": 80, "doksan": 90, "yüz": 100}
	spans = map[string]int64{"hafta": 7, "ay": 30, "yıl": 365, "sene": 365}
	// The endings a length of time can have, so that "ayakkabı" is no month.
	endings = []string{"", "da", "de", "dır", "dir", "dan", "den", "lık", "lik", "ta", "te", "nda", "nde", "sında", "ında", "ın", "nın", "lardır", "lar"}
)

// numbers returns every whole number a phrase says, in digits or in words:
// "10.000", "üç", "on beş", and a week, a month or a year in days. A number
// with a percent sign is part of an offer and does not count.
//
// "fazla", "büyük", "az", "küçük" and "altında" move a bound by one, so the
// numbers next to theirs count too. "En az" and "en fazla" do not: they
// include their bound.
func numbers(phrase string) map[int64]bool {
	text := norm.NFC.String(phrase)
	for _, form := range []*regexp.Regexp{percentBefore, percentAfter} {
		text = form.ReplaceAllString(text, " ")
	}
	// Digits first, as words of their own, so that "10.000" stays one.
	text = anyNumber.ReplaceAllStringFunc(text, func(found string) string {
		m := anyNumber.FindStringSubmatch(found)
		return " " + amount(m[1], "") + " "
	})
	said := map[int64]bool{}
	moved := false
	var last int64 // the number right before the current word, 0 for none
	lastWasTens := false
	before := ""
	for _, raw := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		w := plain(raw)
		if n, err := strconv.ParseInt(w, 10, 64); err == nil {
			said[n], last, lastWasTens = true, n, false
			before = w
			continue
		}
		if n, ok := lookup(tens, w); ok {
			said[n], last, lastWasTens = true, n, true
			before = w
			continue
		}
		if n, ok := lookup(units, w); ok {
			if lastWasTens {
				n += last
			}
			said[n], last, lastWasTens = true, n, false
			before = w
			continue
		}
		if days, ok := span(w); ok {
			if last == 0 {
				last = 1 // "son ayda" is one month
			}
			said[last*days] = true
		}
		switch w {
		case plain("fazla"), plain("büyük"), plain("az"), plain("küçük"), plain("altında"), plain("üstünde"), plain("üzerinde"):
			moved = moved || before != "en"
		}
		last, lastWasTens = 0, false
		before = w
	}
	if moved {
		for _, n := range slices.Collect(maps.Keys(said)) {
			said[n-1], said[n+1] = true, true
		}
	}
	return said
}

func lookup(list map[string]int64, word string) (int64, bool) {
	for name, n := range list {
		if plain(name) == word {
			return n, true
		}
	}
	return 0, false
}

func span(word string) (int64, bool) {
	for name, days := range spans {
		if rest, ok := strings.CutPrefix(word, plain(name)); ok {
			for _, ending := range endings {
				if rest == plain(ending) {
					return days, true
				}
			}
		}
	}
	return 0, false
}
