package mockclaude

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// This file is about the words right next to a phrase about the audience that
// the mock does not know. Turkish puts what narrows a group in front of it:
// "Samsun'daki" before "gold üyelere" says who is meant. And a phrase such as
// "Bursa'daki" waits for somebody behind it, so "öğrencilere" says it there.
// Without them the rule would be for everybody around them.

// word is a word of the brief, or a number.
type word struct {
	from, to int
	// is has small letters only, and one letter for the four that are an i.
	is      string
	capital bool
	// after is the mark between the word before and this one, without the space.
	after string
	// in is the place in found of the phrase that has it, or -1.
	in int
}

var aWord = regexp.MustCompile(`[\p{L}\d]+(?:['’][\p{L}\d]+)*`)

// words returns the words of the brief, each with the phrase it is in.
func (r *reading) words() []word {
	var out []word
	end := 0
	for _, at := range aWord.FindAllStringIndex(r.brief, -1) {
		text := r.brief[at[0]:at[1]]
		w := word{from: at[0], to: at[1], is: fold(text), capital: unicode.IsUpper([]rune(text)[0]), after: strings.TrimSpace(r.brief[end:at[0]])}
		w.in = slices.IndexFunc(r.all, func(f found) bool { return f.from < w.to && w.from < f.to })
		out, end = append(out, w), at[1]
	}
	return out
}

// fold makes small letters of a text, with one letter for the four ways to
// write an i, and one apostrophe.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'İ', 'I', 'ı', 'i':
			return 'i'
		case '’':
			return '\''
		}
		return unicode.ToLower(r)
	}, s)
}

func oneOf(list string) *regexp.Regexp {
	return regexp.MustCompile(`^(?:` + strings.Join(strings.Fields(list), "|") + `)$`)
}

// Endings and words, as fold writes them.
var (
	folk = regexp.MustCompile(`^(?:m[uü][sş]teri|[uü]ye|kullanici|abone)(?:$|l[ae]r|[mydns])|^ki[sş]il[ae]r|^herkes`)
	// Words that say nothing about who somebody is.
	polite = oneOf(`de[gğ]erli sevgili kiymetli sayin b[uü]t[uü]n t[uü]m bir bu [sş]u`)
	joins  = oneOf(`ve veya ya da ile hem ama ayrica ayni zamanda olup`)
	stops  = oneOf(`i[cç]in`)
	// Kinds of people by a word of their own.
	kinds   = oneOf(`sadik yeni eski aktif pasif [oö]zel kadin erkek gen[cç] ya[sş]li emekli [oö][gğ]renci evli bekar vip`)
	special = oneOf(`[oö]zel`)
	// "Samsun'daki", "bölgesindeki", "Samsunlu".
	place    = regexp.MustCompile(`..[dt][ae]ki$`)
	where    = regexp.MustCompile(`'?[dt][ae](?:ki)?$`)
	townsman = regexp.MustCompile(`...l[iuü]$`)
	// "oturan", "indiren", "eden"; and "mağazadan" or "hemen" are none.
	doing   = regexp.MustCompile(`[^dt][ae]n$|^(?:eden|giden|tadan|tutan|satan)$`)
	notDone = oneOf(`hemen zaten aynen tamamen resmen l[uü]tfen bazen zaman nisan ramazan erken derken iken ge[cç]en plan`)
	// "öğrencilere", "emeklileri", and in one: "esnafa".
	inPlural = regexp.MustCompile(`l[ae]r(?:imiz)?(?:[ae]|i)?$`)
	toOne    = regexp.MustCompile(`...[ae]$`)
	verb     = regexp.MustCompile(`[ae]lim$|yor$|[ae]c[ae][gğk]`)
	greeting = oneOf(`merhaba selam g[uü]naydin`)
	// A phrase that says already whom it is about, "alışveriş yapanlara",
	// "gold'a", "30 yaş üstüne", or only where or without whom.
	closed = regexp.MustCompile(`l[ae]r(?:i\p{L}*|[ae])?$|n[ae]$|'(?:[^dt]\p{L}*|[dt][ae]n?)$|hari[cç]$|di[sş]inda$`)
)

// beside takes the words around each phrase about the audience.
func (r *reading) beside() {
	words := r.words()
	for i, f := range slices.Clone(r.all) {
		if f.role != "audience" {
			continue
		}
		first := slices.IndexFunc(words, func(w word) bool { return w.in == i })
		if first < 0 {
			continue
		}
		last := first
		for last+1 < len(words) && words[last+1].in == i {
			last++
		}
		r.inFront(words, first, last)
		if !f.everyone && !closed.MatchString(words[last].is) && (!folk.MatchString(words[last].is) || words[last].is == "üye" || words[last].is == "müşteri") {
			r.behind(words, last)
		}
	}
}

// free says whether a word is there, is in no phrase, and has no mark between
// it and the next one.
func free(words []word, i int) bool {
	return i >= 0 && i+1 < len(words) && words[i].in < 0 && words[i+1].after == ""
}

func (r *reading) inFront(words []word, first, last int) {
	end := first
	for free(words, end-1) && polite.MatchString(words[end-1].is) {
		end--
	}
	from := end
	for free(words, from-1) {
		w := words[from-1].is
		if place.MatchString(w) {
			from--
			if free(words, from-1) && words[from-1].capital { // "Ege bölgesindeki"
				from--
			}
			break
		}
		if doing.MatchString(w) && !notDone.MatchString(w) {
			from--
			for n := 0; n < 2 && free(words, from-1) && !joins.MatchString(words[from-1].is); n++ { // "mobil uygulamamızı indiren"
				from--
			}
			break
		}
		// "Yılbaşına özel" is for the new year, and "özel müşteriler" are special.
		purpose := special.MatchString(w) && free(words, from-2) && toOne.MatchString(words[from-2].is)
		if purpose || !kinds.MatchString(w) && !townsman.MatchString(w) {
			break
		}
		from--
	}
	if window := windowBefore(words, from); window < from {
		from = window
	}
	r.takeWords(words, from, end)
	r.joined(words, from, slices.ContainsFunc(words[first+1:last+1], func(w word) bool { return w.after == "," || joins.MatchString(w.is) }))
}

// windowBefore returns where a window begins that stands apart from its verb:
// "Son 3 ayda ayakkabı" before "satın alan". Without it the rule would have
// another window, and would be about any product.
func windowBefore(words []word, end int) int {
	for i := end - 1; i >= end-6 && free(words, i); i-- {
		if words[i].is == "son" && unicode.IsDigit(rune(words[i+1].is[0])) {
			return i
		}
	}
	return end
}

// joined takes the names that are joined to a phrase in front of it:
// "Diyarbakır ve" before "İzmir'deki", and "Diyarbakır," before "Bursa ve
// İzmir'deki", where the comma stands in a list.
func (r *reading) joined(words []word, at int, list bool) {
	end := at
	for free(words, end-1) && joins.MatchString(words[end-1].is) {
		end--
	}
	if end == at && (!list || words[at].after != ",") {
		return
	}
	from := end
	for from > 0 && words[from-1].in < 0 && (from == end || words[from].after == ",") && isName(words[from-1], words[at]) {
		from--
	}
	r.takeWords(words, from, end)
}

// isName says whether a word in front of "ve" can be one more name of the
// kind of next. Most words with a small letter are none, unless the brief
// writes the names themselves with small letters.
func isName(w, next word) bool {
	if verb.MatchString(w.is) || greeting.MatchString(w.is) || joins.MatchString(w.is) || polite.MatchString(w.is) {
		return false
	}
	return w.capital || !next.capital || inPlural.MatchString(w.is) || where.MatchString(w.is)
}

// behind takes the people that an open phrase waits for: up to the first word
// in the plural, "üniversiteli öğrencilerimize", or one word, "esnafa".
// Between two groups it takes all, "kadın" in "Bursa'daki kadın gold üyelere".
func (r *reading) behind(words []word, last int) {
	from := last + 1
	next := func(i int) bool { return i < len(words) && words[i].in < 0 && words[i].after == "" }
	for next(from) && (polite.MatchString(words[from].is) || joins.MatchString(words[from].is)) {
		from++
	}
	to := from
	for ; next(to); to++ {
		w := words[to].is
		switch {
		case stops.MatchString(w), folk.MatchString(w) && to == from:
			return
		case folk.MatchString(w), inPlural.MatchString(w) && to < from+3:
			r.takeWords(words, from, to+1)
			return
		}
	}
	switch {
	case to == from:
	case to < len(words) && words[to].after == "" && r.all[words[to].in].role == "audience":
		for joins.MatchString(words[to-1].is) || polite.MatchString(words[to-1].is) {
			to--
		}
		r.takeWords(words, from, to)
	case toOne.MatchString(words[from].is):
		r.takeWords(words, from, from+1)
	}
}

// takeWords takes some words as people the mock does not know, unless one of
// them is taken.
func (r *reading) takeWords(words []word, from, to int) {
	if from >= to {
		return
	}
	f := somebody
	f.from, f.to = words[from].from, words[to-1].to
	if !slices.ContainsFunc(r.all, func(o found) bool { return f.from < o.to && o.from < f.to }) {
		r.all = append(r.all, f)
	}
}
