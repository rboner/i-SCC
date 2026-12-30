package audience

import (
	"regexp"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// This file finds a group of people in a phrase that the model called a part
// of the offer, of the tone or of the channels. Such a phrase stops a
// campaign, so what is looked for is narrow: a plural of people with a word
// in front of it that says which ones. "Kadınlara" and "podcast dinleyenlere"
// are not found, because "yazlıklara %30" ends the same way and is about
// goods. All expressions read a word in the form of plain, where every i is
// one letter.
var (
	// "müşterilere", "üyelerimize". Only the plural: "ücretsiz üyelik",
	// "kişiye özel" and "müşteri hizmetleri" are about something else.
	people = regexp.MustCompile(`^(?:müşteri|üye|kullanici|abone|kişi)l[ae]r`)
	// "herkese", and not "herkesin sevdiği" or the code HERKES10.
	everybody = regexp.MustCompile(`^herkes[ei]?$`)
	// "Bursa'dakiler", "Ankaradakilere"; what lies in a cart is no person.
	fromThere = regexp.MustCompile(`^(.+?)'?[dt][ae]kil[ae]r`)
	inTheCart = regexp.MustCompile(`^sepet`)
	// "VIP'lere", "gold'lar". Behind another name, "TV'lerde", it is goods.
	labelled = regexp.MustCompile(`^(.+)'l[ae]r`)

	// A word that something is done to, "yeni koleksiyonu müşterilerimize
	// tanıtalım", or that says when or where, "yılbaşında müşterilerimize":
	// the people behind it are only addressed. The second list ends the same
	// way and says which people: "öğrenci", "evli", "Konya'daki", "30 yaş üstü".
	aside    = regexp.MustCompile(`(?:[iuü]|[dt][ae])$`)
	notAside = regexp.MustCompile(`(?:[cç][iuü]|l[iuü]|(?:[dt][ae]|nce|nra|ne|l)ki)$|^(?:yeni|eski|iyi|üstü|alti|üzeri|arasi)$`)

	// Behind a day, an amount or a percentage something new begins.
	ofAnAmount = regexp.MustCompile(`#[^ ]*(?: kadar)?`)
	ending     = regexp.MustCompile(`(?:'.*|'?[dt][ae]ki)$`)
)

var (
	// polite are words in front of people that do not say which ones.
	polite = words("sadece yalnızca yalnız tek değerli sevgili kıymetli sayın siz sizin")
	// allOfThem are the words that stand for everybody.
	allOfThem = words("herkes tüm bütün")
	// joins stand between two groups of one phrase: "silver ve gold üyelere".
	joins = words("ve veya ya ile")
	// leavesOut says that a phrase names whom the rule does not take.
	leavesOut = words("hariç haricinde haricindeki dışında dışındaki olmayan olmayanlar olmayanlara değil")
	// behind makes what is in front of it a means or a purpose, and no group:
	// "SMS ile müşterilerimize".
	behind = words("ile için")
)

// groupsIn returns the groups of people that a phrase names, each as the
// words that say which people. It returns none for people without such a
// word, "üyelere özel %20": those are the ones of the rule.
func groupsIn(phrase string) [][]string {
	var out [][]string
	var before []string // what stands in front of the next people
	text := ofAnAmount.ReplaceAllString(plain(WithoutDays(phrase)), ",")
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return !partOfWord(r) && r != ' ' }) {
		// Behind a comma something new begins, unless a list of groups goes on:
		// "Bursa'daki, Ankara'daki üyelere".
		if n := len(before); n > 0 && !saysWhich(before[n-1]) {
			before = nil
		}
		for _, w := range strings.Fields(part) {
			place, label := fromThere.FindStringSubmatch(w), labelled.FindStringSubmatch(w)
			var group []string
			switch {
			case everybody.MatchString(w):
				group = []string{"herkes"}
			case people.MatchString(w):
				group = describing(before)
			case place != nil && !inTheCart.MatchString(w):
				group = []string{place[1]}
			case label != nil && isLabel(label[1]):
				group = []string{label[1]}
			case strings.HasPrefix(w, "indirim"):
			default:
				before = append(before, w)
				continue
			}
			before = nil
			if len(group) > 0 {
				out = append(out, group)
			}
		}
	}
	return out
}

func isLabel(name string) bool {
	_, tier := catalog.Resolve(catalog.LoyaltyTier, name)
	return tier || name == "vip"
}

// saysWhich says whether a word can only stand in front of people, or of
// another such word, to say which ones. Kayseri ends like an object and is a
// city.
func saysWhich(w string) bool {
	_, city := catalog.Resolve(catalog.City, w)
	return city || isLabel(w) || notAside.MatchString(w)
}

// describing returns those of the words in front of people that say which
// people they are.
func describing(before []string) []string {
	for len(before) > 0 && polite[before[len(before)-1]] {
		before = before[:len(before)-1] // "SMS ile değerli müşterilerimize"
	}
	if len(before) == 0 {
		return nil
	}
	last := before[len(before)-1]
	if behind[last] || !smallWords[last] && aside.MatchString(last) && !saysWhich(last) {
		return nil
	}
	return naming(before)
}

// naming returns the words of a list that can tell one group from another,
// without what grammar puts behind a name: "Bursa'daki" as "bursa".
func naming(all []string) []string {
	var out []string
	for _, w := range all {
		if smallWords[w] || polite[w] || people.MatchString(w) {
			continue
		}
		if everybody.MatchString(w) {
			w = "herkes"
		} else if place := fromThere.FindStringSubmatch(w); place != nil {
			w = place[1]
		}
		if w = ending.ReplaceAllString(w, ""); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// sameAsTheRule says whether the phrases about the audience already name a
// group: every word of it stands in one of them. Where the rule takes one
// group or another, "silver ve gold üyelere", or leaves one out, "gold hariç
// tüm üyelere", some of the words are not enough: the group is then only a
// part of the audience, or none of it.
func sameAsTheRule(group []string, r Reading) bool {
	if r.Segment.Scope == segment.Everyone && !slices.ContainsFunc(group, func(w string) bool { return !allOfThem[w] }) {
		return true
	}
	either := r.Segment.Rule != nil && r.Segment.Rule.Match == segment.Any && len(r.Segment.Rule.Conditions) > 1
	without, oneOf := map[string]bool{}, map[string]int{}
	if r.Segment.Rule != nil {
		for _, c := range r.Segment.Rule.Conditions {
			without[c.ID] = c.Operator == segment.NotIn
			if c.Operator == segment.In && len(c.Values) > 1 {
				oneOf[c.ID] = 0
			}
		}
	}
	for _, p := range r.Phrases {
		for _, id := range p.ConditionIDs {
			if n, list := oneOf[id]; list && p.Role == RoleAudience {
				oneOf[id] = n + 1
			}
		}
	}
	named := map[string]bool{}
	// The words of phrases that are one list together, by what makes them one.
	together := map[string][]string{}
	for _, p := range r.Phrases {
		if p.Role != RoleAudience {
			continue
		}
		all := strings.FieldsFunc(plain(p.Text), func(r rune) bool { return !partOfWord(r) })
		words := naming(all)
		switch {
		// "Ankara'daki üyelere" and "İzmir'deki üyelere" can be one condition.
		case either:
			together[""] = append(together[""], words...)
		case slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return oneOf[id] > 1 }):
			for _, id := range p.ConditionIDs {
				together[id] = append(together[id], words...)
			}
		case strings.Contains(p.Text, ",") || slices.ContainsFunc(all, func(w string) bool { return joins[w] || leavesOut[w] }) ||
			slices.ContainsFunc(p.ConditionIDs, func(id string) bool { return without[id] }):
			add(named, words, group)
		default:
			add(named, words, words)
		}
	}
	for _, words := range together {
		add(named, words, group)
	}
	return !slices.ContainsFunc(group, func(w string) bool { return !named[w] })
}

// add adds words to a set when all of them stand in within.
func add(set map[string]bool, words, within []string) {
	if slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(within, w) }) {
		return
	}
	for _, w := range words {
		set[w] = true
	}
}

// peopleElsewhere says for each phrase of a reading whether it names a group
// of people although it is called something else, and the phrases about the
// audience do not name that group. When the model calls only "VIP" the offer
// and leaves "üyelere" out, the two are read together.
func peopleElsewhere(r Reading, brief string) []bool {
	var every []string
	for _, p := range r.Phrases {
		every = append(every, p.Text)
	}
	text := spell(brief)
	taken := cover(text, every)
	out := make([]bool, len(r.Phrases))
	for i, p := range r.Phrases {
		if p.Role == RoleAudience || p.Role == RoleOther || notMapped(p) {
			continue // asked about already, or told
		}
		groups := groupsIn(p.Text)
		if words := spell(p.Text); len(groups) == 0 && p.Role == RoleOffer && !inOffer(r.Offer, p.Text) {
			if at := text.find(words, 0); at >= 0 {
				if next := freeWord(text, taken, at+len(words.letters)); people.MatchString(plain(next)) {
					groups = groupsIn(p.Text + " " + next)
				}
			}
		}
		out[i] = slices.ContainsFunc(groups, func(g []string) bool { return !sameAsTheRule(g, r) })
	}
	return out
}

// inOffer says whether a phrase gave the offer something.
func inOffer(o Offer, phrase string) bool {
	if len(offers(phrase)) > 0 {
		return true
	}
	for _, part := range []string{o.Discount, o.Code, o.Ends} {
		if part != "" && (Contains(part, phrase) || Contains(phrase, part)) {
			return true
		}
	}
	return false
}

// freeWord returns the word that follows a place in a brief, when no phrase
// takes it.
func freeWord(text spelled, taken []bool, from int) string {
	for from < len(text.letters) && text.letters[from] == ' ' {
		from++
	}
	to := from
	for to < len(text.letters) && partOfWord(text.letters[to]) && !taken[to] {
		to++
	}
	return string(text.letters[from:to])
}
