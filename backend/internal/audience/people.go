package audience

import (
	"regexp"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// This file looks for people in the phrases that the model called a part of
// the offer, of the tone or of the channels. A rule that goes without a group
// that was meant reaches too many, and nothing else would say so.
//
// Two answers, by how sure the code can be. A city, a tier or "VIP" in front
// of people, "gold üyelere", or in a plural of its own, "Bursa'dakiler", stops
// the campaign unless the rule selects them. Anything else that may name
// people, "30 yaş üstü müşterilere", is told, and whoever approves has to have
// seen it: to stop for that as well would stop ordinary offers, and going on
// without such a phrase would take the condition of an offer away
// ("siparişini tamamlayan müşterilere kargo bedava"). A warning too many is
// the price, and no reason for one more list of words.
//
// All expressions read a word in the form of plain, where every i is one letter.
var (
	// "müşterilere", "üyelerimize", "herkese". Only the plural: "ücretsiz
	// üyelik" and "müşteri hizmetleri" are about something else, and so is the
	// code HERKES10.
	people = regexp.MustCompile(`^(?:(?:m[uü][sş]teri|[uü]ye|kullanici|abone|ki[sş]i)l[ae]r|herkes[ei]?$)`)
	// "gold'lara", "Bursalılar", "Bursa'dakiler".
	ownPlural = regexp.MustCompile(`(?:'|l[iu]|[dt][ae]ki)l[ae]r`)
	// "25 yaşındakilere", and not "takılara".
	fromThere = regexp.MustCompile(`.[dt][ae]kil[ae]r`)
	// "Bursadaki", "Bursalı". Only a city has these: "altındaki" is not of altın.
	ofACity = regexp.MustCompile(`(?:[dt][ae]ki|l[iu])(?:l[ae]r.*)?$`)
)

var (
	// polite are words in front of people that do not say which ones.
	polite = words("sadece yalnızca yalnız tek değerli sevgili kıymetli sayın siz sizin")
	// joins stand between two names: "silver ve gold üyelere".
	joins = words("ve veya ya da ile ,")
	// means is what stands behind a channel or a purpose: "SMS ile müşterilerimize".
	means = words("ile için ,")
	// total is everybody, unless a name stands in front of it: "Konya'daki tüm
	// müşterilere".
	total = words("tüm tum bütün butun")
)

// group is people whom one word can name: a value of a field of the
// catalogue, or "vip", which no field has.
type group struct{ field, value string }

// nameOf returns the group that a word names.
func nameOf(word string) (group, bool) {
	word, _, _ = strings.Cut(word, "'")
	if tier, ok := catalog.Resolve(catalog.LoyaltyTier, word); ok {
		return group{catalog.LoyaltyTier, tier}, true
	}
	if city, ok := catalog.Resolve(catalog.City, ofACity.ReplaceAllString(word, "")); ok {
		return group{catalog.City, city}, true
	}
	return group{value: word}, word == "vip"
}

// inWords returns the words of a phrase, with a comma in the place of
// everything that parts them: a mark, a day, an amount or a percentage.
func inWords(phrase string) []string {
	var text strings.Builder
	for _, r := range plain(WithoutDays(phrase)) {
		if partOfWord(r) || r == ' ' {
			text.WriteRune(r)
		} else {
			text.WriteString(" , ")
		}
	}
	return strings.Fields(text.String())
}

// named returns the groups that a phrase names for certain. A phrase that is
// nothing but names is about people too: the model took "VIP" and left
// "üyelere" out.
func named(words []string) []group {
	var out []group
	// before collects the names in front of a place. What follows a comma is
	// about something else, unless the comma stands between two names.
	before := func(i, found int) {
		for i--; i >= 0; i-- {
			g, ok := nameOf(words[i])
			switch {
			case ok:
				out = append(out, g)
			case words[i] == "," && len(out) == found, !joins[words[i]] && !polite[words[i]] && !total[words[i]]:
				return
			}
		}
	}
	for i, w := range words {
		found := len(out)
		if people.MatchString(w) {
			before(i, found)
		} else if g, ok := nameOf(w); ok && ownPlural.MatchString(w) {
			out = append(out, g)
			before(i, found)
		}
	}
	if len(out) == 0 && !slices.ContainsFunc(words, func(w string) bool {
		_, ok := nameOf(w)
		return !ok && !joins[w]
	}) {
		before(len(words), 0)
	}
	return out
}

// selects says whether everybody whom the rule takes is in the groups. Where
// the rule takes one condition or another, or leaves somebody out, the answer
// is no: working that out would be more code than it is worth.
func selects(r Reading, groups ...group) bool {
	if r.Segment.Rule == nil || r.Segment.Rule.Match == segment.Any && len(r.Segment.Rule.Conditions) > 1 {
		return false
	}
	return !slices.ContainsFunc(groups, func(g group) bool {
		return !slices.ContainsFunc(r.Segment.Rule.Conditions, func(c segment.Condition) bool {
			return c.Field == g.field && c.Operator == segment.In &&
				!slices.ContainsFunc(c.Values, func(v string) bool { return !slices.Contains(groups, group{c.Field, v}) })
		})
	})
}

// mayName says whether a phrase may name people who are not all of the
// audience: by a name that the rule does not select, wherever it stands, by
// any other word in front of people, or by calling them all.
func mayName(r Reading, words []string) bool {
	for i, w := range words {
		g, name := nameOf(w)
		if name && !selects(r, g) || !name && fromThere.MatchString(w) && !strings.HasPrefix(w, "sepet") {
			return true
		}
		if !people.MatchString(w) {
			continue
		}
		everybody, which := strings.HasPrefix(w, "herkes"), false
		for i--; i >= 0 && !means[words[i]] && !people.MatchString(words[i]); i-- {
			_, name := nameOf(words[i])
			switch {
			case name:
				which = true
			case total[words[i]]:
				everybody = true
			case !smallWords[words[i]] && !polite[words[i]]:
				return true
			}
		}
		if everybody && !which && r.Segment.Scope != segment.Everyone {
			return true
		}
	}
	return false
}

// elsewhere is what a phrase that is not about the audience says of people.
type elsewhere int

const (
	nobody elsewhere = iota
	perhaps
	certainly
)

// peopleIn looks at one phrase. One that the model could not map is asked
// about already, one of no known role is told, and the code of the offer is
// no group, whatever it is called.
func peopleIn(r Reading, p Phrase) elsewhere {
	if p.Role == RoleAudience || p.Role == RoleOther || notMapped(p) {
		return nobody
	}
	words := slices.DeleteFunc(inWords(p.Text), func(w string) bool { return Holds([]string{r.Offer.Code}, w) })
	switch groups := named(words); {
	case len(groups) > 0 && !selects(r, groups...):
		return certainly
	case mayName(r, words):
		return perhaps
	}
	return nobody
}
