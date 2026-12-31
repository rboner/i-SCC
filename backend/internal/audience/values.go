package audience

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// A number as a brief writes it: "10.000", "9.999,50", "20", "12,5".
const number = `(\d{1,3}(?:\.\d{3})+|\d+)(?:,(\d+))?`

// The forms of a percentage and of an amount of lira. A sign belongs to the
// number it touches before it belongs to one a space away: in "500₺ 31
// Aralık" the 31 is a day. Each list is in the order in which it is looked
// for, and what one form has taken is out of sight for the next.
var (
	percents = []*regexp.Regexp{
		regexp.MustCompile(`%` + number), regexp.MustCompile(number + `%`),
		regexp.MustCompile(`(?i)\byüzde ` + number), regexp.MustCompile(`% ` + number), regexp.MustCompile(number + ` %`),
	}
	liras = []*regexp.Regexp{
		regexp.MustCompile(number + `₺`), regexp.MustCompile(`₺` + number),
		regexp.MustCompile(`(?i)` + number + ` ?(?:tl|lira|try)`), regexp.MustCompile(number + ` ₺`), regexp.MustCompile(`₺ ` + number),
	}
	anyNumber = regexp.MustCompile(number)
	anyMark   = regexp.MustCompile(`[^\pL\pN\s'’]`)
)

// tidy brings a text to the form the expressions above are written for: one
// Unicode form, every kind of space as one plain space, and one letter i.
// Text that was pasted from a page has spaces that do not break, which the
// expressions would not see as space.
func tidy(text string) string { return string(spell(text).letters) }

// take calls found for every place of the forms in a text and returns the
// text with those places blank. Nothing else moves.
func take(text string, forms []*regexp.Regexp, found func(at int, whole, decimals string)) string {
	for _, form := range forms {
		for _, m := range form.FindAllStringSubmatchIndex(text, -1) {
			if before, _ := utf8.DecodeLastRuneInString(text[:m[2]]); unicode.IsLetter(before) {
				continue // the 20 of KIS20
			}
			decimals := ""
			if m[4] >= 0 {
				decimals = text[m[4]:m[5]]
			}
			found(m[0], text[m[2]:m[3]], decimals)
			text = text[:m[0]] + strings.Repeat(" ", m[1]-m[0]) + text[m[1]:]
		}
	}
	return text
}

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
// and "₺500". Percentages come first, then amounts, then codes, each in the
// order in which they stand.
func offers(text string) []string {
	var out []string
	add := func(value string) {
		if !slices.Contains(out, value) {
			out = append(out, value)
		}
	}
	rest := tidy(text)
	for _, kind := range []struct {
		forms []*regexp.Regexp
		write func(n string) string
	}{
		{percents, func(n string) string { return "%" + n }},
		{liras, func(n string) string { return n + " TL" }},
	} {
		type place struct {
			at    int
			value string
		}
		var places []place
		rest = take(rest, kind.forms, func(at int, whole, decimals string) {
			places = append(places, place{at, kind.write(amount(whole, decimals))})
		})
		slices.SortFunc(places, func(a, b place) int { return a.at - b.at })
		for _, p := range places {
			add(p.value)
		}
	}
	for _, code := range codes(norm.NFC.String(text)) {
		add(code)
	}
	return out
}

// noCode is a word in capitals that can come right after the word "kod" and is
// none: a channel, or an amount without a space.
var noCode = regexp.MustCompile(`^(?:SMS|\d*(?:TL|TRY|L[İI]RA))$`)

// added returns the words of a discount that a text does not have. Numbers, their
// units and codes are compared elsewhere. A word with another ending is the same
// word: "indirim" and "indirimli", "montlar" and "montlarda".
func added(discount, text string) string {
	apart := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && tidy(string(r)) != "'" }
	has := strings.FieldsFunc(plain(text), apart)
	values := offers(discount)
	var out []string
	for _, word := range strings.FieldsFunc(norm.NFC.String(discount), apart) {
		w, _, _ := strings.Cut(plain(word), "'")
		if w == "" || smallWords[w] || amountWords[w] || strings.ContainsFunc(w, unicode.IsDigit) || slices.ContainsFunc(values, func(v string) bool { return plain(v) == w }) {
			continue
		}
		if !beginsIn(text, w) && !slices.ContainsFunc(has, func(h string) bool { return len([]rune(h)) > 2 && strings.HasPrefix(w, h) }) {
			out = append(out, string([]rune(word)[:len([]rune(w))]))
		}
	}
	return strings.Join(out, " ")
}

var amountWords = words("tl try lira liralık yüzde")

// codes returns the words of a text that look like the code of an offer:
// capital letters followed by a number, or any word in capitals that comes
// right after the word "kod". One that begins with a number needs three of them:
// "2XL" is a size. "Kodu SMS ile gönderelim" has none. With a number in it, a word
// right after "kod" is one in small letters too: "kod: yaz20".
func codes(text string) []string {
	var out []string
	announced := false
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' }) {
		if w = strings.Trim(w, "-"); w == "" {
			continue
		}
		written := w
		if announced && strings.ContainsFunc(w, unicode.IsDigit) {
			w = strings.ToUpper(w)
		}
		capitals, digits, other := 0, 0, 0
		first := 0 // the capitals in front of the first digit
		for _, r := range w {
			switch {
			case unicode.IsUpper(r):
				capitals++
				if digits == 0 {
					first++
				}
			case r == '-':
			case unicode.IsDigit(r):
				digits++
			default:
				other++
			}
		}
		switch {
		case other == 0 && first >= 2 && digits > 0, other == 0 && announced && (first >= 2 || capitals >= 3) && !noCode.MatchString(w):
			out = append(out, written)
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
	// "Ki" makes "the last month's" of a month: "geçen ayki", "son 3 aydakilere". What
	// follows it is an ending of its own, so that "aykırı" is no month.
	withKi = regexp.MustCompile(`^(.+?)ki(?:(?:ler|n).*)?$`)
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
	text := take(tidy(phrase), percents, func(int, string, string) {})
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
	// A mark is a word too: "40 yaş, altı aydır" has a six, "31 yaş altı" has none.
	text = anyMark.ReplaceAllString(text, " , ")
	for _, raw := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ',' }) {
		w := plain(raw)
		if w == "," {
			before, lastWasTens = w, false // the number in front of it is still that of "6-ay"
			continue
		}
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
		if w == plain("altı") && (before == plain("yaş") || before == plain("yaşın")) {
			moved, last, lastWasTens, before = true, 0, false, w // "31 yaş altı" is under 31, and no six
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
		if movesABound(w) && before != "en" {
			moved = true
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

// movesABound says whether a word makes a bound exclude its number. The words
// for a place can have more endings: "altında", "altındaki". "Üzerinden" is no
// place: "site üzerinden", "üzerinden 60 gün geçti".
func movesABound(w string) bool {
	switch w {
	case plain("fazla"), plain("büyük"), plain("az"), plain("küçük"):
		return true
	}
	for _, place := range []string{"altında", "üstünde", "üzerinde"} {
		if ending, ok := strings.CutPrefix(w, plain(place)); ok && !strings.HasPrefix(ending, "n") {
			return true
		}
	}
	return false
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
	if m := withKi.FindStringSubmatch(word); m != nil {
		word = m[1]
	}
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
