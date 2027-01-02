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
	// Any verb that says it about itself: "almasın", "eklemeyelim", "istemiyoruz".
	never = regexp.MustCompile(`..m(?:[iuü]yor.*|[ae](?:y[ae]lim|yin(?:iz)?|yiz|y[ae]c[ae](?:k(?:l[ae]r)?|[gğ]i[mz])|sin(?:l[ae]r)?))$`)
	// Those that are good for the group: "kaçırmasın", "unutmayalım", "geç kalmasın".
	kind = regexp.MustCompile(`^(?:ka[cç]ir(?:il)?|atla|unut|kal|bekle|ertele)m`)
	// A verb for sending has more forms with a "no", and a noun with "-me" that
	// looks like one: "göndermesek", "gönderilmez", "gönderemedik", "gönderme".
	unsent = regexp.MustCompile(stem + `(?:m[ae]|y?[ae]m[ae](?:z|di))`)
	must   = regexp.MustCompile(stem + `m[ae]li`) // "göndermeliyiz"
	// "Göndermek", "göndermeyi", "gönderilmesini": what comes behind says whether
	// they get it. A form that is missing here is taken for a "no".
	asNoun = regexp.MustCompile(stem + `m[ae](?:k.*|l[ae]r.*|miz.*|n(?:i.*)?|y[iae]|si(?:n(?:i|[ae]|d[ae]n?))?)$`)
	// "Yazma setleri", "gitme fırsatı", and "göndermeden önce".
	bare, compound = regexp.MustCompile(stem + `m[ae]$`), regexp.MustCompile(`^(?:setleri|firsati|kampanyasi|zamani)`)
	without, first = regexp.MustCompile(stem + `m[ae]d[ae]n$`), regexp.MustCompile(`^[oö]nce$`)
	// "Olmaz", "bulmadık", "istemem", "doğru değil", "gerek yok", "vazgeçtik".
	denies = regexp.MustCompile(`m[ae](?:z(?:l[ae]r|[ds].*)?|di(?:[kmn]|niz|l[ae]r)?)$|^istem[ae]m$|^de[gğ]il|^yok|^vazge[cç][^m]`)
	// What makes a yes of it: "sakınca yok", "vazgeçmedik", "ihmal etmeyelim".
	against = regexp.MustCompile(`^(?:sakinca|ihmal)$`)
	doubled = regexp.MustCompile(`^(?:vazge[cç]|unut)m`)
	// What begins something else, and what begins a reason: "çünkü gelmiyorlar".
	turns  = regexp.MustCompile(`^(?:ama|fakat|ancak|[cç][uü]nk[uü])$`)
	reason = regexp.MustCompile(`^[cç][uü]nk[uü]$`)
)

// reach is how many words behind a noun are looked at for a "no".
const reach = 4

// getsNothing asks about a group with such a verb behind it, in the same part of a
// sentence. Of two groups in front of the verb it is about the nearer one.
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
		if nearest >= 0 {
			r.ask(nearest, "Mock bu olumsuz ifadeyi okuyamıyor.")
			r.all[nearest].to, r.all[nearest].unsent = words[end].to, true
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
	yes := i > 0 && against.MatchString(words[i-1].is)
	switch {
	case never.MatchString(is):
		return i, !yes && !kind.MatchString(is)
	case !unsent.MatchString(is), must.MatchString(is):
		return 0, false
	case asNoun.MatchString(is), bare.MatchString(is) && compound.MatchString(next), without.MatchString(is) && first.MatchString(next):
	default:
		return i, true
	}
	for j := i + 1; j < len(words) && j <= i+reach && !words[j].apart; j++ {
		switch w := words[j].is; {
		case turns.MatchString(w), against.MatchString(w), doubled.MatchString(w):
			return 0, false
		case denies.MatchString(w):
			return j, true
		}
	}
	return 0, false
}
