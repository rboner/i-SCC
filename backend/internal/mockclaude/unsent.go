package mockclaude

import "regexp"

// This file is about a group that is named and gets nothing: "gold üyelere SMS
// göndermiyoruz", "platin üyeler almasın". Read without the verb, it would be the
// audience. So a verb with a "no" in it makes a question of the group in front of
// it, unless it stands in a list of those that say something else.
//
// It goes word by word, since "atma" stands in "hatırlatma" too. The words are
// folded, so an "ı" is an "i" here.

// stem is a verb for sending, also in the passive: "yaz", "yazıl".
const stem = `^(?:g[oö]nder|yolla|yaz|at|gi[td]|ilet|duyur|bildir|ver)(?:[iuü][ln]|n)?`

var (
	// Any verb that says it about itself: "almasın", "eklemeyelim", "istemiyoruz",
	// "almamalı", "etmedik", "yararlanamaz". Not "geçirmez", which is said of boots.
	never = regexp.MustCompile(`..m(?:[iuü]yor.*|[ae](?:y[ae]lim|yin(?:iz)?|yiz|y[ae]c[ae](?:k(?:l[ae]r)?|[gğ]i[mz])|sin(?:l[ae]r)?|m[ae]li.*|di(?:k|l[ae]r)))$|[ae]m[ae]z(?:l[ae]r)?$`)
	// The short form, when nothing stands behind it: "duyuru yapma".
	short = regexp.MustCompile(`^(?:yap|et|ekle|al)m[ae]$`)
	// Those that are good for the group: "kaçırmasın", "unutmayalım", "vazgeçmedik".
	kind = regexp.MustCompile(`^(?:ka[cç]ir(?:il)?|atla|unut(?:ul)?|[cç]ekin|ertele|vazge[cç])m(?:[iuü]yor|[ae](?:y[ae][lc]|yi[nz]|sin|di))`)
	// And words that make it so: "ihmal etmeyelim", "geç kalmasın", "sakınca yok".
	against = regexp.MustCompile(`^(?:sakinca|sorun|ihmal|ge[cç]|mahrum|habersiz|bo[sş]una|[uü]cret.*)$`)
	// A verb for sending has more forms with a "no", and a noun with "-me" that
	// looks like one: "göndermesek", "gönderilmez", "gönderemem", "gönderme".
	unsent = regexp.MustCompile(stem + `(?:m[ae]|y?[ae]m[ae](?:z|di|m$))`)
	must   = regexp.MustCompile(stem + `m[ae]li`) // "göndermeliyiz"
	// "Göndermek", "göndermeyi", "gönderilmesini": what comes behind says whether
	// they get it. A form that is missing here is taken for a "no".
	asNoun = regexp.MustCompile(stem + `m[ae](?:k.*|l[ae]r.*|miz.*|n(?:i.*)?|y[iae]|si(?:n(?:i|[ae]|d[ae]n?))?)$`)
	// "Yazma setleri", "gitme fırsatı", and "göndermeden önce".
	bare, compound = regexp.MustCompile(stem + `m[ae]$`), regexp.MustCompile(`^(?:seti|setleri|firsati|kampanyasi|zamani)`)
	without, first = regexp.MustCompile(stem + `m[ae]d[ae]n$`), regexp.MustCompile(`^[oö]nce$`)
	// "Olmaz", "bulmadık", "istemem", "doğru değil", "gerek yok", "vazgeçtik".
	denies = regexp.MustCompile(`m[ae](?:z(?:l[ae]r|[ds].*)?$|di)|^istem[ae]m$|^de[gğ]il|^yok|^vazge[cç]`)
	// What begins something else: "çünkü mağazaya gelmiyorlar", and "göndermek
	// istediğimiz mesaj hazır değil".
	reason  = regexp.MustCompile(`^[cç][uü]nk[uü]$`)
	ofThing = regexp.MustCompile(`[dt][iuü][gğ][iuü]`)
	digit   = regexp.MustCompile(`\d`)
)

// getsNothing asks about a group with such a verb behind it, in the same part of a
// sentence. Of two groups in front of the verb it is about the nearer one. The
// phrase goes on to the verb, but not over a number: that may be the offer.
func (r *reading) getsNothing() {
	words := r.words()
	part := 0 // where the part begins that a word is in
	for i, w := range words {
		if reason.MatchString(w.is) {
			part = w.from
		}
		end, no := saysNo(words, i)
		if !no {
			continue
		}
		nearest := -1
		for j, f := range r.all {
			if f.from >= part && f.to <= w.from && samePart.MatchString(r.brief[f.to:w.from]) && (nearest < 0 || f.to > r.all[nearest].to) {
				nearest = j
			}
		}
		if nearest < 0 {
			continue
		}
		r.ask(nearest, "Mock bu olumsuz ifadeyi okuyamıyor.")
		r.all[nearest].unsent = true
		if !digit.MatchString(r.brief[r.all[nearest].to:words[end].to]) {
			r.all[nearest].to = words[end].to
		}
	}
}

// saysNo says whether a word is a verb that says that nobody sends, or that
// somebody does not get it, and with which word that is said: itself, or one
// behind it.
func saysNo(words []word, i int) (end int, no bool) {
	is, next := words[i].is, ""
	if i+1 < len(words) && !words[i+1].apart {
		next = words[i+1].is
	}
	switch {
	case never.MatchString(is), next == "" && short.MatchString(is):
		return i, !kind.MatchString(is) && !(i > 0 && against.MatchString(words[i-1].is))
	case !unsent.MatchString(is), must.MatchString(is):
		return 0, false
	case asNoun.MatchString(is), bare.MatchString(is) && compound.MatchString(next), without.MatchString(is) && first.MatchString(next):
	default:
		return i, true
	}
	for j := i + 1; j < len(words) && !words[j].apart; j++ {
		switch w := words[j].is; {
		case reason.MatchString(w), ofThing.MatchString(w), against.MatchString(w), kind.MatchString(w):
			return 0, false
		case denies.MatchString(w):
			return j, true
		}
	}
	return 0, false
}
