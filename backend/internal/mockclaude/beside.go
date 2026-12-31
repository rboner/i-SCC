package mockclaude

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// This file is about the words right next to a phrase about the audience that
// the mock does not know. Turkish puts what narrows a group in front of it:
// "Samsun'daki" before "gold üyelere" says who is meant. And a phrase such as
// "Bursa'daki" waits for somebody behind it, so "öğrencilere" says it there.
// Without them the rule would be for everybody around them.
//
// It goes by lists and by the ends of words, so it is right about most briefs
// and never about all. testdata/briefs.tsv says how many.

// word is a word of the brief, or a number.
type word struct {
	from, to int
	// is has small letters only, and one letter for the four that are an i.
	is      string
	capital bool
	// after is the mark between the word before and this one: nothing when
	// there is only space, and a line break when there is one, which parts
	// two words like a full stop.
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
		w := word{from: at[0], to: at[1], is: fold(text), capital: unicode.IsUpper([]rune(text)[0]), after: strings.Trim(r.brief[end:at[0]], " \t\r\u00a0")}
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

// is matches a whole word against a list, as fold writes it.
func is(list string) *regexp.Regexp {
	return regexp.MustCompile(`^(?:` + strings.Join(strings.Fields(list), "|") + `)$`)
}

// ends matches the end of a word.
func ends(list string) *regexp.Regexp {
	return regexp.MustCompile(`(?:` + strings.Join(strings.Fields(list), "|") + `)$`)
}

// The people themselves: "müşterilere", "üyemiz", and without an ending "üye",
// which goes on in "üye olan".
var (
	folk     = regexp.MustCompile(`^(?:m[uü][sş]teri|[uü]ye|kullanici|abone)(?:$|l[ae]r|[mydns])|^ki[sş]il[ae]r|^herkes`)
	bareFolk = is(`m[uü][sş]teri [uü]ye kullanici abone`)
)

// Words that say nothing about who somebody is.
var (
	polite   = is(`de[gğ]erli sevgili kiymetli sayin b[uü]t[uü]n t[uü]m bir bu [sş]u`)
	joins    = is(`ve veya ya da ile hem ama ayrica ayni zamanda olup`)
	purpose  = is(`i[cç]in`)
	greeting = is(`merhaba selam g[uü]naydin`)
	verb     = ends(`[ae]lim yor [ae]c[ae][gğk] [dt][iuü]`)
)

// Words in front of people that say which ones.
var (
	kinds   = is(`elmas bronz sadik yeni eski aktif pasif [oö]zel kadin erkek gen[cç] ya[sş]li emekli [oö][gğ]renci evli bekar vip`)
	special = is(`[oö]zel`)
	// "Samsun'daki", "bölgesindeki"; and with it "trabzon'da".
	place = ends(`..[dt][ae]ki`)
	where = ends(`'?[dt][ae](?:ki)?`)
	// "Samsunlu", and not "ilgili".
	townsman = ends(`...l[iuü]`)
	notATown = is(`ilgili s[uü]rekli modeli oteli okulu yili kanali g[uü]zeli`)
	// "oturan", "indiren", "eden", and not "mağazadan" or "hemen".
	doing   = ends(`[^dt][ae]n ^eden ^giden ^tadan ^tutan ^satan`)
	notDone = is(`hemen zaten aynen tamamen resmen l[uü]tfen bazen zaman nisan ramazan erken derken iken ge[cç]en plan acilen halen [sş]ahsen kismen yakinen`)
	// "mağazamızda", "mağazamızın", "açılışına", "mağazamız": no adjective.
	inflected = ends(`[ae] [iuü] [dt][ae]n [iuü]n m[iuü]z`)
)

// People behind a phrase that waits for them.
var (
	// "öğrencilerimize", "gençlerine", "kadınların", "öğrencilerle".
	inPlural = ends(`l[ae]r(?:i|imiz)?(?:n?[ae]|n?i|n?in|n?[dt][ae]n?|l[ae])?`)
	aGroup   = ends(`l[ae]r(?:imiz)?[aei]`)
	toOne    = ends(`...[ae]`) // "esnafa"
	// A phrase that says already whom it is about, "alışveriş yapanlara",
	// "yapana", "gold'a", "30 yaş üstüne", or only where or without whom.
	closed = ends(`l[ae]r(?:i\p{L}*|[ae])? [ae]n[ae] [iuü]n[ae] '(?:[^dt]\p{L}*|[dt][ae]n?) hari[cç] di[sş]inda`)
	// "İstanbul'un" waits for somebody.
	genitive = ends(`'n?[iuü]n`)
)

// isTown says whether a word is the name of a town of the catalogue, with
// whatever ending it has.
func isTown(w string) bool {
	name, _, _ := strings.Cut(w, "'")
	_, bare := catalog.Resolve(catalog.City, name)
	_, ok := catalog.Resolve(catalog.City, where.ReplaceAllString(name, ""))
	return bare || ok
}

// waits says whether a phrase is not whole without somebody behind it, by its
// last word.
func waits(last string) bool {
	if _, town := catalog.Resolve(catalog.City, last); town || bareFolk.MatchString(last) || genitive.MatchString(last) {
		return true
	}
	return !closed.MatchString(last) && !folk.MatchString(last)
}

// beside takes the words around each phrase about the audience, in the order
// in which the phrases stand in the brief.
func (r *reading) beside() {
	slices.SortFunc(r.all, func(a, b found) int { return a.from - b.from })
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
		from := r.inFront(words, first)
		// A window belongs to something that was done.
		if f.verdict != "mapped" || len(f.conditions) > 0 && (f.conditions[0].Type == segment.Event || f.conditions[0].Type == segment.CartAbandoned) {
			from = windowBefore(words, from)
		}
		r.takeWords(words, from, first)
		r.joined(words, from, slices.ContainsFunc(words[first+1:last+1], func(w word) bool { return w.after == "," || joins.MatchString(w.is) }))
		if waits(words[last].is) {
			r.behind(words, last)
		}
	}
}

// free says whether a word is there, is in no phrase, and has no mark between
// it and the next one.
func free(words []word, i int) bool {
	return i >= 0 && i+1 < len(words) && words[i].in < 0 && words[i+1].after == ""
}

// inFront returns where the words begin that say more about the people of a
// phrase, in front of it.
func (r *reading) inFront(words []word, first int) int {
	from := first
	for free(words, from-1) && polite.MatchString(words[from-1].is) {
		from--
	}
	start := from
	for free(words, from-1) {
		w := words[from-1].is
		switch {
		case place.MatchString(w):
			from--
			if free(words, from-1) && words[from-1].capital { // "Ege bölgesindeki"
				from--
			}
			return from
		case doing.MatchString(w) && !notDone.MatchString(w):
			from--
			for n := 0; n < 2 && free(words, from-1) && !joins.MatchString(words[from-1].is); n++ { // "mobil uygulamamızı indiren"
				from--
			}
			return from
		// "Yılbaşına özel" is for the new year, and "özel müşteriler" are special.
		case special.MatchString(w) && free(words, from-2) && toOne.MatchString(words[from-2].is):
			return unlessPolite(from, start, first)
		case kinds.MatchString(w), townsman.MatchString(w) && !notATown.MatchString(w):
			from--
		case from == start && !inflected.MatchString(w) && free(words, from-2) && place.MatchString(words[from-2].is):
			return from - 2 // "Samsun'daki mevcut"
		default:
			return unlessPolite(from, start, first)
		}
	}
	return unlessPolite(from, start, first)
}

// unlessPolite leaves polite words alone that have nothing in front of them.
func unlessPolite(from, start, first int) int {
	if from == start {
		return first
	}
	return from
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
	if free(words, at-1) {
		switch words[at-1].is {
		case "ve", "veya":
			end--
		case "da": // "ya da", and not "bu yıl da"
			if free(words, at-2) && words[at-2].is == "ya" {
				end -= 2
			}
		case "ile": // "Samsun ile", and not "kampanya ile"
			if free(words, at-2) && words[at-2].capital {
				end--
			}
		}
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
// kind of next. A word with a small letter is none, unless next is a town that
// the brief writes with a small letter too, or the word says itself what it is.
func isName(w, next word) bool {
	if verb.MatchString(w.is) || greeting.MatchString(w.is) || joins.MatchString(w.is) || polite.MatchString(w.is) {
		return false
	}
	return w.capital || !next.capital && isTown(next.is) || aGroup.MatchString(w.is) || kinds.MatchString(w.is) || where.MatchString(w.is)
}

// behind takes the people that a phrase waits for: up to the first word in the
// plural, "üniversiteli öğrencilerimize", or one word, "esnafa". Between two
// groups it takes all, "kadın" in "Bursa'daki kadın gold üyelere".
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
		case purpose.MatchString(w), folk.MatchString(w) && to == from:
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
