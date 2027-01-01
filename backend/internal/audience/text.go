package audience

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// spelled is a text in the one form in which a phrase is looked for in a
// brief: one Unicode form, the four ways to write the letter i as one, every
// apostrophe and every quotation mark as one, and every run of space as one
// space. Nothing else is evened out. There is no fuzzy matching and no
// stemming: a phrase that is only similar to the brief is not in it.
//
// This is not the folding of the catalogue, which goes further and reads ş
// as s: a name may be written without its Turkish letters, a quotation may
// not.
type spelled struct {
	letters []rune
	// at has, for each letter, where it stands in original.
	at       []int
	original []rune
}

func spell(s string) spelled {
	out := spelled{original: []rune(norm.NFC.String(s))}
	space := true // leading space is dropped
	for i, r := range out.original {
		switch r {
		case 'İ', 'I', 'ı', 'i':
			r = 'i'
		case '\u0307':
			// Some programs write "i̇": an i and a dot of its own.
			continue
		case '’', '‘', '`', '´', 'ʼ', '′':
			r = '\''
		case '“', '”', '„', '«', '»', '″':
			r = '"'
		}
		if unicode.IsSpace(r) {
			if space {
				continue
			}
			r = ' '
		}
		space = r == ' '
		out.letters = append(out.letters, r)
		out.at = append(out.at, i)
	}
	if n := len(out.letters); n > 0 && out.letters[n-1] == ' ' {
		out.letters, out.at = out.letters[:n-1], out.at[:n-1]
	}
	return out
}

// find returns where a phrase begins in a text, at or after from, or -1.
func (s spelled) find(phrase spelled, from int) int {
	if len(phrase.letters) == 0 {
		return -1
	}
	for i := from; i+len(phrase.letters) <= len(s.letters); i++ {
		if slices.Equal(s.letters[i:i+len(phrase.letters)], phrase.letters) {
			return i
		}
	}
	return -1
}

// quoted returns where a phrase stands in a brief in whole words, at or after
// from, or -1. "Alışveriş yap" does not stand in "alışveriş yapmayanlara": what
// is left of the word can turn the phrase into its opposite. What follows an
// apostrophe is an ending, and "İstanbul" stands in "İstanbul'daki".
func (s spelled) quoted(phrase spelled, from int) int {
	cut := func(at int) bool { return s.inWord(at-1, false) && s.inWord(at, false) }
	for i := s.find(phrase, from); i >= 0; i = s.find(phrase, i+1) {
		if !cut(i) && !cut(i+len(phrase.letters)) {
			return i
		}
	}
	return -1
}

// cover returns, for each letter of a brief, whether one of the phrases
// takes it. A phrase that stands in the brief twice takes the first place
// that is not taken yet, so two phrases with the same words take both.
func cover(brief spelled, phrases []string) []bool {
	taken := make([]bool, len(brief.letters))
	for _, p := range phrases {
		phrase := spell(p)
		first, place := -1, -1
		for i := brief.quoted(phrase, 0); i >= 0; i = brief.quoted(phrase, i+1) {
			if first < 0 {
				first = i
			}
			if slices.Contains(taken[i:i+len(phrase.letters)], false) {
				place = i
				break
			}
		}
		if place < 0 {
			place = first
		}
		if place < 0 {
			continue
		}
		for i := range phrase.letters {
			taken[place+i] = true
		}
	}
	return taken
}

// smallWords are the words that a brief may hold outside of every phrase
// without anyone being told: they ask for the campaign itself, or join two
// parts of it. The README lists them.
var smallWords = words(`
	ve veya ya da ile ama ayrıca de da ki bu bir için olarak lütfen
	gönder gönderin gönderelim gönderilsin yolla yollayalım at atalım ilet iletelim
	duyur duyuralım duyurulsun bildir bildirelim haber ver verelim yap yapalım yapılsın yazalım tanıtalım
	olsun olan olanlar istiyoruz istiyorum
	kampanya kampanyası kampanyayı mesaj mesajı
	müşteri müşteriler müşterilere müşterilerimize müşterilerimizi kullanıcılara kullanıcılarımıza üyelere üyelerimize
`)

func words(list string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(list) {
		set[plain(w)] = true
	}
	return set
}

// plain is a word as the lists of this package hold it: spelled, and in
// small letters.
func plain(word string) string {
	return strings.ToLower(string(spell(word).letters))
}

// unused returns the stretches of a brief that no phrase takes, in the words
// of the brief, without the small words at their ends. Punctuation between
// two of them does not cut a stretch; a word that is taken does.
func unused(brief string, phrases []string) []string {
	text := spell(brief)
	all := text.words(cover(text, phrases))
	small := func(w word) bool {
		return smallWords[strings.ToLower(string(text.letters[w.from:w.to]))]
	}
	var out []string
	for i := 0; i < len(all); {
		if !all[i].free {
			i++
			continue
		}
		j := i
		for j < len(all) && all[j].free {
			j++
		}
		run := all[i:j]
		for len(run) > 0 && small(run[0]) {
			run = run[1:]
		}
		for len(run) > 0 && small(run[len(run)-1]) {
			run = run[:len(run)-1]
		}
		if len(run) > 0 {
			out = append(out, string(text.original[text.at[run[0].from]:text.at[run[len(run)-1].to-1]+1]))
		}
		i = j
	}
	return out
}

// word is a word of a text, from one letter to before another one. It is free
// when no phrase takes a letter of it.
type word struct {
	from, to int
	free     bool
}

// words returns the words of a text. A mark that stands alone is none.
func (text spelled) words(taken []bool) []word {
	var all []word
	for i := 0; i < len(text.letters); {
		if !partOfWord(text.letters[i]) {
			i++
			continue
		}
		w, says := word{from: i, free: true}, false
		for i < len(text.letters) && partOfWord(text.letters[i]) {
			if taken[i] {
				w.free = false
			}
			says = says || unicode.IsLetter(text.letters[i]) || unicode.IsDigit(text.letters[i])
			i++
		}
		w.to = i
		if says {
			all = append(all, w)
		}
	}
	return all
}

// partOfWord says whether a letter belongs to a word: "%20" and "İstanbul'da" are
// one word each. "İzmir-Bursa" are two, because a phrase can take one of them.
func partOfWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' || r == '%' || r == '₺'
}
