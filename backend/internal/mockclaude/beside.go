package mockclaude

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// This file is about the words right next to a phrase about the audience that
// the mock does not know. Turkish puts what narrows a group in front of it:
// "Samsun'daki" before "gold üyelere" says who is meant. And "Bursa'daki" waits
// for somebody behind it, so "öğrencilere" says it there. Without them the rule
// would be for everybody around them.
//
// It looks at one word on each side and at a name before "ve". It is kept that
// short on purpose: testdata/briefs.tsv has the briefs that it gets wrong.

// word is a word of the brief, or a number.
type word struct {
	from, to int
	is       string // folded
	capital  bool
	// apart says that there is a mark or the end of a line in front of it.
	apart bool
}

var (
	aWord = regexp.MustCompile(`[\p{L}\d]+(?:['’][\p{L}\d]+)*`)
	// The people themselves, "müşterilere", or that nobody follows: "için". And
	// words that do not say which. "Haziran" is here because it ends like "oturan".
	folk   = regexp.MustCompile(`^(?:m[uü][sş]teri|[uü]ye|kullanici|ki[sş]iler|herkes|i[cç]in$)`)
	little = regexp.MustCompile(`^(?:de[gğ]erli|sevgili|sayin|kiymetli|b[uü]t[uü]n|t[uü]m|bu|ve|veya|ya|da|ama|fakat|ancak|olup|haziran)$`)
	// "Samsun'daki", "bölgesindeki", "oturan", "indiren", and kinds of people.
	which = regexp.MustCompile(`..[dt][ae]ki$|[lnpry][ae]n$|^(?:sadik|yeni|eski|aktif|kadin|erkek|gen[cç]|emekli|[oö][gğ]renci|vip)$`)
	// "Bursa'daki", "Bursalı", "alışveriş yapan", "yapmamış", "30 yaş üstü", "Bursa hariç".
	waits = regexp.MustCompile(`(?:[dt][ae]ki|l[iuü]|[ae]n|m[iuü][sş]|hari[cç]|l[ae]rin|[uü]st[uü]|[uü]zeri|alti|b[uü]y[uü]k|k[uü][cç][uü]k)$`)
	// "Konya'dakilerden", "küçüklerin", "Bursa hariç": the people are named already,
	// unless the next word says to whom, "öğrencilere" or "velilerine".
	ofThem = regexp.MustCompile(`l[ae]r(?:d[ae]n|in)$|^hari[cç]$`)
	toThem = regexp.MustCompile(`l[ae]r(?:in)?[ae]$`)
)

// fold makes small letters of a text, with one letter for the four ways to
// write an i.
func fold(s string) string {
	return strings.ToLower(strings.NewReplacer("İ", "i", "I", "i", "ı", "i").Replace(s))
}

func (r *reading) words() []word {
	var out []word
	end := 0
	for _, at := range aWord.FindAllStringIndex(r.brief, -1) {
		text := r.brief[at[0]:at[1]]
		out = append(out, word{
			from: at[0], to: at[1], is: fold(text), capital: unicode.IsUpper([]rune(text)[0]),
			apart: strings.Trim(r.brief[end:at[0]], " \t\r\u00a0") != "",
		})
		end = at[1]
	}
	return out
}

// beside takes the words around each phrase about the audience.
func (r *reading) beside() {
	words := r.words()
	for _, f := range slices.Clone(r.all) {
		if f.role != "audience" {
			continue
		}
		first := slices.IndexFunc(words, func(w word) bool { return w.to > f.from })
		next := first
		for next < len(words) && words[next].from < f.to {
			next++
		}
		// In front, past the little words: "Samsun'daki", or "Diyarbakır" when
		// one of them was "ve", "veya" or "ya da".
		before, joined := first-1, false
		for before >= 0 && !words[before+1].apart && little.MatchString(words[before].is) {
			joined = joined || strings.HasPrefix(words[before].is, "ve") || words[before].is == "ya"
			before--
		}
		if before >= 0 && !words[before+1].apart && (which.MatchString(words[before].is) || joined && words[before].capital) {
			r.take(words[before])
		}
		// Behind, past the little words, when the phrase waits for somebody.
		last := words[next-1].is
		for next < len(words) && !words[next].apart && little.MatchString(words[next].is) {
			next++
		}
		if next < len(words) && !words[next].apart && waits.MatchString(last) && f.unsent == 0 && (!ofThem.MatchString(last) || toThem.MatchString(words[next].is)) && !folk.MatchString(last) && !folk.MatchString(words[next].is) {
			r.take(words[next])
		}
	}
}

// take makes a word a phrase about people whom the mock does not know, unless
// another phrase has it.
func (r *reading) take(w word) {
	if slices.ContainsFunc(r.all, func(f found) bool { return f.from < w.to && w.from < f.to }) {
		return
	}
	f := somebody
	f.from, f.to = w.from, w.to
	r.all = append(r.all, f)
}
