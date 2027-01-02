package mockclaude

import (
	"regexp"
	"strings"
)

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
	// "almamalı", "etmedik", "yararlanamaz", "vazgeçtik". Not "geçirmez",
	// which is said of boots.
	never = regexp.MustCompile(`..m(?:[iuü]yor.*|[ae](?:y[ae]lim|yin(?:iz)?|yiz|y[ae]c[ae](?:k(?:l[ae]r)?|[gğ]i[mz])|sin(?:l[ae]r)?|m[ae]li.*|di(?:[kmn]|l[ae]r)))$|` +
		`..[ae]m[ae]z(?:l[ae]r)?$|^istem[ae]m$|^vazge[cç](?:t|iy|in|[ae]l|m|$)`)
	// The short form, when nothing stands behind it: "duyuru yapma".
	short = regexp.MustCompile(`^(?:yap|et|ekle|al)m[ae]$`)
	// Those that are good for the group: "kaçırmasın", "unutmayalım", "vazgeçmedik",
	// and two words that are, or that are about something else.
	kind  = regexp.MustCompile(`^(?:ka[cç]ir(?:il)?|atla|unut(?:ul)?|[cç]ekin|ertele|vazge[cç])m(?:[iuü]yor|[ae](?:y[ae][lc]|yi[nz]|sin|di|m[ae]li))`)
	pairs = regexp.MustCompile(`^(?:ihmal et|bo[sş]una bekle|(?:ge[cç]|mahrum|\S+s[iuü]z) kal|[uü]creti? al|sakinca g[oö]r|sorun )|m[ae](?:dik|z) bir$`)
	// "Gerek yok" stands for a verb. Behind a noun any "yok" does, but for "sakınca yok".
	needless, harmless = regexp.MustCompile(`^(?:gerek|l[uü]zum|ihtiya[cç])$`), regexp.MustCompile(`^(?:sakinca|sorun)$`)
	// A verb for sending has more forms with a "no", and a noun with "-me" that
	// looks like one: "göndermesek", "gönderilmez", "gönderemem", "gönderme".
	unsent = regexp.MustCompile(stem + `(?:m[ae]|y?[ae]m[ae](?:z|m$))`)
	must   = regexp.MustCompile(stem + `m[ae]li`) // "göndermeliyiz"
	// "Göndermek", "göndermeyi", "gönderilmesini": what comes behind says whether
	// they get it. A form that is missing here is taken for a "no".
	asNoun = regexp.MustCompile(stem + `m[ae](?:k.*|l[ae]r.*|miz.*|n(?:i.*)?|y[iae]|si(?:n(?:i|[ae]|d[ae]n?))?)$`)
	// "Yazma setleri", "gitme fırsatı", and "göndermeden önce".
	bare, compound = regexp.MustCompile(stem + `m[ae]$`), regexp.MustCompile(`^(?:seti|setleri|firsati|kampanyasi|zamani)`)
	without, first = regexp.MustCompile(stem + `m[ae]d[ae]n$`), regexp.MustCompile(`^[oö]nce$`)
	// What says no of such a noun: "doğru değil", "fark etmez".
	denies = regexp.MustCompile(`^de[gğ]il|m[ae]z(?:l[ae]r|[ds].*)?$`)
	// What begins something else: "ama acil değil", "göndermek istediğimiz mesaj
	// hazır değil", and a reason: "çünkü mağazaya gelmiyorlar".
	but    = regexp.MustCompile(`^(?:ama|fakat|ancak)$`)
	ofThat = regexp.MustCompile(`[dt][iuü][gğ][iuü]`)
	reason = regexp.MustCompile(`^[cç][uü]nk[uü]$`)
)

// getsNothing asks about a group with such a verb behind it, in the same part of a
// sentence. Of two groups in front of the verb it is about the nearer one. The
// phrase goes on to the verb, so that nothing in it is taken for everybody, but not
// over an "ama": in "SMS gönderelim ama mesaj çok uzun olmasın" the channel is theirs.
func (r *reading) getsNothing() {
	words := r.words()
	part, turn := 0, 0 // where the part begins that a word is in, and the last "ama"
	for i, w := range words {
		if reason.MatchString(w.is) {
			part = w.from
		}
		if but.MatchString(w.is) {
			turn = w.from
		}
		nearest, until := -1, len(r.brief) // the group in front, and where the next one begins
		for j, f := range r.all {
			switch {
			case f.from >= part && f.to <= w.from && samePart.MatchString(r.brief[f.to:w.from]) && (nearest < 0 || f.to > r.all[nearest].to):
				nearest = j
			case f.from > w.from:
				until = min(until, f.from)
			}
		}
		if nearest < 0 {
			continue
		}
		if end, no := saysNo(words, i, until); no {
			r.ask(nearest, "Mock bu olumsuz ifadeyi okuyamıyor.")
			if r.all[nearest].unsent == 0 {
				r.all[nearest].unsent = r.all[nearest].to
			}
			if turn < r.all[nearest].to {
				r.all[nearest].to = words[end].to
			}
		}
	}
}

// saysNo says whether a word is a verb that says that nobody sends, or that
// somebody does not get it, and with which word that is said: itself, or one
// behind it and in front of until.
func saysNo(words []word, i, until int) (end int, no bool) {
	is, before, next := words[i].is, "", ""
	if i > 0 {
		before = words[i-1].is
	}
	if i+1 < len(words) && !words[i+1].apart {
		next = words[i+1].is
	}
	switch {
	case never.MatchString(is), next == "" && short.MatchString(is):
		good := kind.MatchString(is) || pairs.MatchString(before+" "+is) || pairs.MatchString(is+" "+next)
		return i, !good
	case strings.HasPrefix(is, "yok"):
		return i, needless.MatchString(before)
	case !unsent.MatchString(is), must.MatchString(is):
		return 0, false
	case asNoun.MatchString(is), bare.MatchString(is) && compound.MatchString(next), without.MatchString(is) && first.MatchString(next):
	default:
		return i, true
	}
	for j := i + 1; j < len(words) && !words[j].apart && words[j].from < until; j++ {
		switch w := words[j].is; {
		case but.MatchString(w), ofThat.MatchString(w), reason.MatchString(w):
			return 0, false
		case denies.MatchString(w), strings.HasPrefix(w, "yok") && !harmless.MatchString(words[j-1].is):
			return j, true
		}
	}
	return 0, false
}

// offerInside reads an offer that stands only in what is asked about: "gold
// üyelere %20 indirim verelim ama mesaj çok uzun olmasın". It is the offer of the
// brief, and nobody would be told that it is missing.
func (r *reading) offerInside() {
	if r.discount != nil {
		return
	}
	for i, f := range r.all {
		if f.unsent > 0 && offerWords.MatchString(r.brief[f.unsent:f.to]) {
			r.all[i].to = f.unsent
		}
	}
	r.offer()
}
