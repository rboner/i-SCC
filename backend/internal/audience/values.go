package audience

import (
	"fmt"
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

// aSpace is a space, also one that does not break. tidy makes plain ones of them,
// and not every text went through it.
const aSpace = `[ \x{A0}\x{202F}]`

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
	// A point in front of the kuruş of an amount, "99.90 TL", and of the part of a
	// percentage, "%12.5". It is read as the comma.
	// In "10.01 %20 indirim" and "18.30 ₺500" the sign belongs to the number behind
	// it, and the point to a day or a time. When another number follows "₺", the
	// point is one of an amount only where no day could be: "99.90 ₺ 3 taksit". With
	// the sign right in front it always is: "₺99.90".
	pointed = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(\d)\.(\d{1,2}(?: ?(?:tl|lira|try)|%(?:\D|$)| ?[₺%]\s*(?:[^\d\s]|$)))`),
		regexp.MustCompile(`((?:^|\D)% ?\d+)\.(\d{1,2}(?:\D|$))`),
		regexp.MustCompile(`((?:^|[^\d.])\d+(?:\.\d{3})*)\.((?:00|1[3-9]|[2-9]\d)(?:₺| ₺(?:\D|$)))`),
		regexp.MustCompile(`((?:^|[^\d.])(?:3[2-9]|[4-9]\d|\d{3,}|\d{1,3}(?:\.\d{3})+))\.(\d{1,2} ?₺)`),
		regexp.MustCompile(`(₺\d+(?:\.\d{3})*)\.(\d{1,2}(?:\D|$))`),
	}
	// "20 % 10.01'e kadar" and "20 % 10 Ocak'a kadar": of two numbers the sign
	// belongs to the one in front when the one behind is a day, unless the one in
	// front is the end of a day, an hour or a code itself: "31.01 % 20 Ocak indirimi".
	behindIsADay = regexp.MustCompile(`(?i)((?:^|[^\pL\d.,:/_-]|(?:^|\D):)\d{1,3}(?:,\d{1,2}|\.\d)?)` + aSpace + `%` + aSpace +
		`(\d{1,2}(?:\.(?:0[1-9]|1[0-2])(?:\D|$)|\.\d{1,2}\.\d{2,4}|/\d{1,2}|` + aSpace + `(?:` + strings.Join(months, "|") + `)))`)
	anyMark = regexp.MustCompile(`[^\pL\pN\s'’]`)
)

// tidy brings a text to the form the expressions above are written for: one
// Unicode form, every kind of space as one plain space, and one letter i.
// Text that was pasted from a page has spaces that do not break, which the
// expressions would not see as space.
func tidy(text string) string { return string(spell(text).letters) }

// take calls found for every place of the forms in a text and returns the
// text with a # at each of those places. Nothing else moves.
func take(text string, forms []*regexp.Regexp, found func(at int, whole, decimals string)) string {
	text = behindIsADay.ReplaceAllString(text, "$1%  $2")
	for _, p := range pointed {
		text = p.ReplaceAllString(text, "$1,$2")
	}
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
			text = text[:m[0]] + "#" + strings.Repeat(" ", m[1]-m[0]-1) + text[m[1]:]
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

// months are the names of the months as a text can write them: with either i,
// and with the ğ that the k of two of them becomes before an ending.
var months = []string{"oca[kğ]", "şubat", "mart", "n[iıİ]san", "may[iıİ]s", "haz[iıİ]ran", "temmuz", "ağustos", "eylül", "ek[iıİ]m", "kas[iıİ]m", "aral[iıİ][kğ]"}

// A day of a month: "10 Ocak", "10 Ocak'a kadar", "10.01.2027", "10.01" and
// "10/1". "3.5" is a number: with a point and without a year the month has two
// digits. What stands around a day is looked at by the code. In the pattern
// it would be used up, and the second day of "01.01-10.01" not seen.
var (
	namedDay = regexp.MustCompile(`(?i)(\d{1,2})[\s\p{Zs}]+(?:(` + strings.Join(months, ")|(") + `))`)
	// share is what says that "1/2" is a half and not the first of February:
	// "1/2 fiyatına", "fiyatın 1/3'ünü". "Ücretsiz" and "fiyatlar" say nothing of the kind.
	share = regexp.MustCompile(`(?i)^(?:['’]s?[iıİuü](?:n\p{L}*)?(?:$|\PL)|[\t\p{Zs}]*(?:(?:f[iıİ]yat|oran|tutar)(?:[iıİa]|\PL|$)|(?:bedel|ücret)[iıİ]|porsiyon|l[iıİ]tre|lt|kg|k[iıİ]lo|kollu))`)
	// hourInFront is what makes "18.10" an hour: "10 Ocak saat 18.10'a kadar", and
	// "10 Ocak Cuma saat 18.10'a kadar". A "saat"
	// behind any other word can be a watch, "akıllı saat", or a count, "son 24 saat".
	hourInFront = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}\s\p{Zs}]|20[2-9]\d|gün(?:ü|den)?|yar[ıi]n|akşam[ıi]?|gece|sabah|öğlen|geç|` +
		`pazar(?:tes[iıİ])?|cuma(?:rtes[iıİ])?|sal[ıiI]|çarşamba|perşembe)[\t\p{Zs}]*\bsaat[\t\p{Zs}]*$`)
	// inARow is the rest of "3/6/9/12 taksit".
	inARow = regexp.MustCompile(`^/\d`)
	// yearBehind is the year of "10 Ocak 2027", right behind the day.
	yearBehind  = regexp.MustCompile(`^[\s\p{Zs}]+(20[2-9]\d)(?:\D|$)`)
	numberedDay = regexp.MustCompile(`(\d{1,2})(?:/(\d{1,2})(?:/\d{2,4})?|\.(\d{1,2})\.\d{2,4}|\.(0[1-9]|1[0-2]))`)
)

// Days returns the days of a month that a text names, each once and in one
// form: the number of the day and of the month, "10.1".
func Days(text string) []string {
	days, _, _ := splitDays(text)
	return days
}

// Years returns, for each day that Days returns, the years that stand next to it.
func Years(text string) map[string][]string {
	_, years, _ := splitDays(text)
	return years
}

// WithoutDays returns a text with "#" in the place of its days, percentages
// and amounts, for whoever looks for other numbers in it.
func WithoutDays(text string) string {
	_, _, rest := splitDays(text)
	return rest
}

// WithoutAmounts returns a text with "#" in the place of its percentages and
// amounts only.
func WithoutAmounts(text string) string {
	none := func(int, string, string) {}
	return take(take(norm.NFC.String(text), percents, none), liras, none)
}

func splitDays(text string) (days []string, years map[string][]string, rest string) {
	years = map[string][]string{}
	// "%20 Ocak indirimi" is an offer of January, and no 20th.
	rest = WithoutAmounts(text)
	for _, form := range []*regexp.Regexp{namedDay, numberedDay} {
		for _, m := range form.FindAllStringSubmatchIndex(rest, -1) {
			before, _ := utf8.DecodeLastRuneInString(rest[:m[0]])
			whole, after := rest[m[0]:m[1]], rest[m[1]:]
			next, _ := utf8.DecodeRuneInString(after)
			if unicode.IsDigit(before) || unicode.IsLetter(before) || strings.ContainsRune(".,/", before) || unicode.IsDigit(next) || whole == "24/7" || strings.Contains(whole, "/") && inARow.MatchString(after) {
				continue
			}
			if unicode.IsLetter(next) && anotherWord([]rune(whole), []rune(after)) {
				continue // "4 ocaklı"
			}
			day, _ := strconv.Atoi(rest[m[2]:m[3]])
			if day <= 24 && strings.Count(whole, ".") == 1 && hourInFront.MatchString(rest[:m[0]]) {
				continue
			}
			month := 0
			for group := 2; 2*group < len(m); group++ {
				if m[2*group] < 0 {
					continue
				}
				if month = group - 1; form == numberedDay {
					month, _ = strconv.Atoi(rest[m[2*group]:m[2*group+1]])
				}
			}
			if day < 1 || day > 31 || month < 1 || month > 12 || isFraction(whole, after, day, month) || isRowOfThree(whole) {
				continue
			}
			value := fmt.Sprintf("%d.%d", day, month)
			if !slices.Contains(days, value) {
				days = append(days, value)
			}
			if year := yearOf(whole, after); year != "" {
				years[value] = append(years[value], year)
			}
			rest = rest[:m[0]] + strings.Repeat("#", m[1]-m[0]) + rest[m[1]:]
		}
	}
	return days, years, rest
}

// isFraction says whether what looks like a day is a part of something. after is
// the text behind it.
func isFraction(whole, after string, day, month int) bool {
	return day < month && strings.Count(whole, "/") == 1 && share.MatchString(after)
}

// isRowOfThree says whether what looks like a day with its year is three numbers in
// a row, "3/6/12 taksit" or "6/12/36 taksit": no offer ends in 2012 or in 2036.
func isRowOfThree(whole string) bool {
	parts := strings.Split(whole, "/")
	return len(parts) == 3 && len(parts[2]) == 2 && (parts[2] < "25" || parts[2] > "35")
}

// yearOf returns the year of a day, or nothing when none stands next to it.
func yearOf(whole, after string) string {
	parts := strings.FieldsFunc(whole, func(r rune) bool { return r == '/' || r == '.' })
	if len(parts) == 3 {
		return "20" + parts[2][len(parts[2])-2:]
	}
	if m := yearBehind.FindStringSubmatch(after); m != nil {
		return m[1]
	}
	return ""
}

// Day writes a day that Days returned for a person.
func Day(value string) string {
	day, month, _ := strings.Cut(value, ".")
	names := []string{"Ocak", "Şubat", "Mart", "Nisan", "Mayıs", "Haziran", "Temmuz", "Ağustos", "Eylül", "Ekim", "Kasım", "Aralık"}
	n, err := strconv.Atoi(month)
	if err != nil || n < 1 || n > len(names) {
		return value
	}
	return day + " " + names[n-1]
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

// added returns the words and the numbers of a discount that a text does not have.
// Percentages, amounts and codes are compared elsewhere.
func added(discount, text string) []string {
	discount, text = withoutPoints(discount), withoutPoints(text)
	offered, has := spell(discount), spell(text).stems()
	values, others, said := offers(discount), otherNumbers(discount), otherNumbers(text)
	var out []string
	for _, w := range offered.stems() {
		is := func(other string) bool { return plain(other) == w.says }
		var known bool
		switch {
		case smallWords[w.says], unitOrCode.MatchString(w.says), slices.ContainsFunc(values, is):
			known = true
		case w.number > 0 && slices.Contains(said, strconv.FormatInt(w.number, 10)):
			known = true
		case strings.ContainsFunc(w.says, unicode.IsDigit):
			known = !slices.Contains(others, w.says) || slices.Contains(said, w.says)
		default:
			known = slices.ContainsFunc(has, w.same)
		}
		if !known {
			out = append(out, string(offered.original[offered.at[w.from]:offered.at[w.to-1]+1]))
		}
	}
	return out
}

// inLine puts words that are told into one line. Two numbers in words that stood
// apart do so there as well: "on, beş" and not "on beş", which is another number.
func inLine(words []string) string {
	isNumber := func(word string) bool { return spell(word).stems()[0].number > 0 }
	var out strings.Builder
	for i, w := range words {
		if i > 0 && isNumber(words[i-1]) && isNumber(w) {
			out.WriteString(",")
		}
		if i > 0 {
			out.WriteString(" ")
		}
		out.WriteString(w)
	}
	return out.String()
}

// withoutPoints writes "1.500 puan" as "1500 puan", which is how another one may
// write it. An amount of lira is read the same in both forms. The points of
// "10.01.2027" are left: what looks like a number there has digits around it.
func withoutPoints(text string) string {
	out, done := "", 0
	for _, at := range anyNumber.FindAllStringIndex(text, -1) {
		n := text[at[0]:at[1]]
		if !digitInFront.MatchString(text[:at[0]]) && !digitBehind.MatchString(text[at[1]:]) {
			n = strings.ReplaceAll(n, ".", "")
		}
		out, done = out+text[done:at[0]]+n, at[1]
	}
	return out + text[done:]
}

var (
	digitInFront = regexp.MustCompile(`\d\.?$`)
	digitBehind  = regexp.MustCompile(`^\.?\d`)
)

// unitOrCode is a word that only says what a number or a word next to it is.
var unitOrCode = regexp.MustCompile(`^(?:tl|try|lira\pL*|yüzde|kod\pL*)$`)

// otherNumbers returns the numbers of a text that belong to no percentage, amount or
// code, the 3 and the 2 of "3 al 2 öde", also when they are written as words.
func otherNumbers(text string) []string {
	ignore := func(int, string, string) {}
	var out []string
	for _, w := range spell(take(take(tidy(text), percents, ignore), liras, ignore)).stems() {
		if w.number > 0 {
			out = append(out, strconv.FormatInt(w.number, 10))
		} else if _, err := strconv.ParseInt(w.says, 10, 64); err == nil {
			out = append(out, w.says)
		}
	}
	return out
}

// stem is a word of a text without what follows an apostrophe: the "Bursa" of
// "Bursa'da". A number of several words is one: "on iki", "yüz yirmi beş".
type stem struct {
	from, to int
	says     string // in small letters
	number   int64  // what a word for a number stands for, 0 for any other word
}

func (text spelled) stems() []stem {
	var out []stem
	inside := func(i int) bool {
		return i >= 0 && i < len(text.letters) && (unicode.IsLetter(text.letters[i]) || unicode.IsDigit(text.letters[i]))
	}
	for i := 0; i < len(text.letters); i++ {
		from := i
		for inside(i) {
			i++
		}
		ending := from > 1 && text.letters[from-1] == '\'' && text.letters[from-2] != ' '
		if i > from && !ending {
			out = text.add(out, stem{from: from, to: i, says: strings.ToLower(string(text.letters[from:i]))})
		}
	}
	return out
}

// add puts a word behind the others. When it goes on with the number in front of
// it, the two become one. A mark between them keeps them apart: "yirmi, beş".
func (text spelled) add(words []stem, w stem) []stem {
	w.number, _ = lookup(units, w.says)
	if w.number == 0 {
		w.number, _ = lookup(tens, w.says)
	}
	if last := len(words) - 1; last >= 0 {
		before := words[last]
		n := together(before.number, w.number)
		if n > 0 && strings.TrimSpace(string(text.letters[before.to:w.from])) == "" {
			w.from, w.says, w.number = before.from, before.says+" "+w.says, n
			words = words[:last]
		}
	}
	return append(words, w)
}

// together returns the number that two words for a number make, or 0 when they
// are two numbers: "on iki" is 12, "yüz yirmi" 120 and "iki yüz" 200.
func together(a, b int64) int64 {
	switch {
	case a == 0 || b == 0:
		return 0
	case b < 10 && a%10 == 0, b < 100 && a%100 == 0:
		return a + b
	case b == 100 && a > 1 && a < 10:
		return a * b
	}
	return 0
}

// same says whether two words are the same number, or the same word with another
// ending.
func (w stem) same(o stem) bool {
	if w.number > 0 && o.number > 0 || strings.Contains(w.says+o.says, " ") {
		return w.number == o.number
	}
	return w.says == o.says || sameWord(w.says, o.says)
}

// shortEnding is an ending of at most two letters, as of "montun", "çaya" and
// "öder", or none. A word can also lose its last letter to one: the "p" of "kitap"
// in front of the "bı" of "kitabı". The "aj" of "montaj" is no ending.
var shortEnding = regexp.MustCompile(`^(?:[aeıiuünmkptçr]|[^aeıioöuü][aeıiuü]|[aeıiuü][mnkzrşp])?$`)

// sameWord says whether two words differ in their ending only: "indirim" and
// "indirimli", "ürünlerimizde" and "ürünlerde", "kitap" and "kitabı". The fewer
// letters they share, the less may follow. "Ücretsiz" is another word than "ücret".
func sameWord(a, b string) bool {
	x, y := []rune(a), []rune(b)
	n := 0
	for n < min(len(x), len(y)) && x[n] == y[n] {
		n++
	}
	restX, restY := string(x[n:]), string(y[n:])
	without := func(rest string) bool {
		return slices.ContainsFunc([]string{"siz", "suz", "süz"}, func(s string) bool { return strings.HasPrefix(rest, s) })
	}
	short := func(rest string) bool {
		return shortEnding.MatchString(rest) || strings.HasPrefix(rest, "ler") || strings.HasPrefix(rest, "lar")
	}
	switch {
	case without(restX), without(restY):
		return false
	case n >= 5:
		return true
	}
	return short(restX) && short(restY) && (n == 4 || n == 3 && (restX == "" || restY == ""))
}

// The words that say that a code is near. The first ones can stand right in front
// of it: "kod", "kodunuz", "kuponumuz", "kodunu". The others stand behind it, as in
// "YAZ20 koduyla", or in front of one in capitals.
var (
	beforeACode = regexp.MustCompile(`^(?:kod|kupon)(?:u[mn](?:uz)?)?u?$`)
	behindACode = []string{"kodla", "koduyla", "kodumuzla", "kodunuzla"}
)

var (
	// Words, marks, and the signs that something else begins behind.
	wordOrMark = regexp.MustCompile(`[\pL\p{Nd}_-]+|[.,:;!?\n]|[(\[–—|/•]`)
	aMark      = regexp.MustCompile(`^[.,:;!?\n]$`)
	// Brackets around the word itself, "KIS20 (indirim kodu)", begin nothing new.
	aboutTheCode = regexp.MustCompile(`[(\[]((?:\pL+ )?(?i:(?:kod|kupon)(?:u[mn](?:uz)?)?(?:u|la|uyla)?))[)\]]`)
)

// codes returns the words of a text that look like the code of an offer:
// capital letters followed by a number, or any word in capitals that comes
// right after the word "kod". One that begins with a number needs three of them,
// and one with a single letter two digits: "2XL" is a size, and "A4" a sheet. "Kodu SMS ile gönderelim" has none. With a number in it, a word
// right after "kod" is one in small letters too: "kod: yaz20".
func codes(text string) []string {
	var out []string
	announced := false
	last, lastIsCode, colon := "", false, false
	text = strings.ReplaceAll(text, "\u0307", "") // the dot of "i̇", as in spell
	text = aboutTheCode.ReplaceAllString(text, " $1 ")
	for _, w := range wordOrMark.FindAllString(text, -1) {
		if aMark.MatchString(w) {
			// What was said in front of a mark is over, and "kodunuz:" names a code,
			// also one on the next line.
			lastIsCode = false
			if w != "\n" {
				colon = w == ":" && (beforeACode.MatchString(last) || slices.Contains(behindACode, last))
				announced = announced || colon && beforeACode.MatchString(last)
			}
			continue
		}
		dashBehind := strings.HasSuffix(w, "-")
		if strings.HasPrefix(w, "-") {
			lastIsCode = false
		}
		if w = strings.Trim(w, "-_([–—|/•"); w == "" {
			// "PS5 (kodunuz YAZLIK)" and "PS5 - kodunuz YAZLIK": what follows is not
			// about the word in front. A colon is not undone by it.
			lastIsCode = false
			continue
		}
		written, previous := w, last
		last = plain(w)
		next, inFront, named := announced && beforeACode.MatchString(previous), lastIsCode, colon
		lastIsCode, colon = false, false
		if next && strings.ContainsFunc(w, unicode.IsDigit) && (named || !beginsAsACount.MatchString(last)) {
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
			case r == '-', r == '_':
			case unicode.IsDigit(r):
				digits++
			default:
				other++
			}
		}
		switch {
		case other == 0 && first >= 2 && digits > 0, other == 0 && announced && (first >= 2 || capitals >= 3 || next && strings.HasPrefix(previous, "kod") && first == 1 && digits >= 2) && !noCode.MatchString(last) && (named || !oneCount.MatchString(last)):
			out = append(out, written)
			announced, lastIsCode = false, true
		default:
			switch {
			case beforeACode.MatchString(last), slices.Contains(behindACode, last):
				// In "KIS20 kupon kodunuz iphone15 modellerinde" the code has been said.
				announced, lastIsCode = !inFront, inFront
			case last == "indirim": // "kodu ... indirim" is still about the code
				lastIsCode = inFront
			default:
				announced = false
			}
		}
		lastIsCode = lastIsCode && !dashBehind
	}
	return out
}

const (
	aCount   = `g[üu]n|hafta|ay|yil|sene|saat|dakika|kez|defa|ki[şs]i|adet`
	anAmount = `tl|try|lira`
	aShare   = `l[iuü]k` // "20lik" and "20likte", and not "20LIKE"
	// anEnding is what stands behind a noun: "24saatliğine", "3günden", "smsle".
	anEnding = `(?:l[iuü][kğ]?|l[ae]r|y?l[ae]|[dt][ae]n?|[dt][iuü]r|n?[iuü]n|y?[aeiuü])*`
)

// The words for numbers, and for lengths of time in days.
var (
	units = map[string]int64{"bir": 1, "iki": 2, "üç": 3, "dört": 4, "beş": 5, "altı": 6, "yedi": 7, "sekiz": 8, "dokuz": 9}
	tens  = map[string]int64{"on": 10, "yirmi": 20, "otuz": 30, "kırk": 40, "elli": 50, "altmış": 60, "yetmiş": 70, "seksen": 80, "doksan": 90, "yüz": 100}
	spans = map[string]int64{"hafta": 7, "ay": 30, "yıl": 365, "sene": 365}
	// What can come right after the word "kod" and is none: a channel, or an
	// amount or a percentage without a space, "100liralık" and "20lik". Like the
	// counts below it is looked for in what plain makes of a word.
	noCode = regexp.MustCompile(`^(?:sms|e-?(?:posta|mail)|\d*(?:` + anAmount + `)(?:s[iuü]n?)?|\d+` + aShare + `(?:l[ae]r?|[dt][ae]n?|[dt][iuü]r|$))` + anEnding + `$`)
	// A length of time or a count, "3GÜN" in "kodu 3GÜN geçerli". Behind a colon,
	// "kod: 20YIL", it is a code all the same. "20AYRICALIK" only begins like one:
	// in capitals it is a code, in small letters, as "5yıldızlı", it is none. The
	// same goes for an amount: "100tlüzeri". "10ayse20" ends in a number and is one.
	oneCount       = regexp.MustCompile(`^\d+(?:` + aCount + `)` + anEnding + `$`)
	beginsAsACount = regexp.MustCompile(`^\d+(?:` + aCount + `|` + anAmount + `|` + aShare + `)\pL*$`)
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
// moved says that a word such as "fazla", "büyük", "az", "küçük" or "altında"
// leaves a bound out. "En az" and "en fazla" do not: they include theirs.
func numbers(phrase string) (said map[int64]bool, moved bool) {
	text := take(tidy(phrase), percents, func(int, string, string) {})
	// Digits first, as words of their own, so that "10.000" stays one.
	text = anyNumber.ReplaceAllStringFunc(text, func(found string) string {
		m := anyNumber.FindStringSubmatch(found)
		n := amount(m[1], m[2])
		if strings.Contains(n, ".") {
			return " buçuk " // "1.500,75" says neither 1500 nor 1501, and "1,5 ay" no month
		}
		return " " + n + " "
	})
	said = map[int64]bool{}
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
		if days, ok := span(w); ok && before != plain("buçuk") {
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
	return said, moved
}

// wholeNumbers returns the numbers of a phrase for something that is counted in
// whole ones, a year of age or a purchase. There "more than 3" can be written
// as "at least 4", so next to a word that leaves a bound out the numbers beside
// it count too. Money has no number beside another one.
func wholeNumbers(phrase string) map[int64]bool {
	said, moved := numbers(phrase)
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

// namesAPeriod says whether a phrase names a length of time: "14 gün", "iki
// haftada", "son ayda". It goes by whole words, so "3 ayakkabı" is none.
func namesAPeriod(phrase string) bool {
	counted := false
	for _, raw := range strings.FieldsFunc(tidy(phrase), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		w := plain(raw)
		_, long := span(w)
		if rest, ok := strings.CutPrefix(w, plain("gün")); ok && !long {
			long = slices.Contains([]string{"", "de", "dür", "den", "lük", "ün", "ler", "lerde"}, rest)
		}
		if long && counted {
			return true
		}
		_, digits := strconv.ParseInt(w, 10, 64)
		_, isUnit := lookup(units, w)
		_, isTen := lookup(tens, w)
		counted = digits == nil || isUnit || isTen || w == plain("son") || w == plain("geçen") || w == plain("bu")
	}
	return false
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
