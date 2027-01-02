package content

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/audience"
)

// This file looks for promises without a number of their own: something for
// nothing, half the price, a gift, and "3 al 2 öde". The list of words is
// short, and a promise in other words passes.

// free and gift are each one promise in several words: a text may say the
// offer in another word of its row. "Hediye" alone is no promise, a text may
// well be about gifts; it is one with these words next to it, or at the end
// of a sentence.
var (
	free = []string{"ücretsiz", "ucretsiz", "bedava", "bedelsiz", "kargo bizden", "kargonuz bizden"}
	half = []string{"yarı fiyat"}
	gift = []string{"hediyemiz", "hediyeniz", "hediye ediyoruz", "hediye veriyoruz", "hediye çeki", "hediye kazan", "bizden hediye", "hediye bizden", "hediye!", "hediye."}
)

const number = `(\d+|b[ıiİ]r|[ıiİ]k[ıiİ]|üç|dört|beş)`

var (
	// bundle is "3 al 2 öde", "3 kitap alın, 2 kitap ödeyin" and "1 alana 1
	// ürün bedava". It ends in the word that says what kind it is.
	bundle = regexp.MustCompile(`(?i)` + number + `(?: \p{L}+ | ?)al(?:ana|[ıiİ]n|[ıiİ]p)?,? (?:- )?` + number + `\.?(?: \p{L}+)? (öde|bedava|[üu]crets[iİ]z|bedels[iİ]z|hed[iİ]ye)\p{L}*`)

	// ownGift is a gift that is no promise beyond the offer: the discount
	// itself ("250 TL indirim hediye ediyoruz", where WithoutAmounts has put a
	// # in the place of the amount, or "teşekkür hediyemiz: 250 TL"), or one
	// that the reader is to choose.
	ownGift = regexp.MustCompile(`(?i)# *(?:'?l[ıiİ]k)?(?: ?[iİ]nd[iİ]r[iİ]m\p{L}*)? ?hed[iİ]ye\p{L}*(?: çek\p{L}*)?|(?:^|[^\p{L}])en \p{L}+ hed[iİ]ye\p{L}*|hed[iİ]yen[iİ]z[iİ] seç\p{L}*|hed[iİ]ye[mn][iİ]z: ?# *(?:'?l[ıiİ]k)? *(?:[iİ]nd[iİ]r[iİ]m)? *(?:[.,!\n]|$)`)

	// A subject and a text end a sentence without a full stop.
	giftAtTheEnd = regexp.MustCompile(`(?i)(hed[iİ]ye) ?(?: \. |$)`)
)

// bundlesIn returns the bundles of a text by what they promise, the two
// numbers and whether it is less to pay or something for nothing, in their
// order, with the words of each; and the text without them.
func bundlesIn(text string) (kinds []string, words map[string]string, rest string) {
	words = map[string]string{}
	digits := func(n string) string {
		if _, err := strconv.Atoi(n); err == nil {
			return n
		}
		n = strings.NewReplacer("İ", "i", "I", "i", "ı", "i").Replace(n)
		return strconv.Itoa(slices.Index([]string{"", "bir", "iki", "üç", "dört", "beş"}, strings.ToLower(n)))
	}
	rest = bundle.ReplaceAllStringFunc(text, func(found string) string {
		m := bundle.FindStringSubmatch(found)
		kind := digits(m[1]) + " " + digits(m[2]) + " free"
		if strings.EqualFold(m[3], "öde") {
			kind = digits(m[1]) + " " + digits(m[2]) + " pay"
		}
		if words[kind] == "" {
			kinds, words[kind] = append(kinds, kind), found
		}
		return "."
	})
	return kinds, words, rest
}

// promised holds the promises in words against the offer, in both directions.
// An offer that has one next to a number, "%20 ve ücretsiz kargo", is asked
// about too: the number alone would pass. The code of the offer is no promise,
// whatever it is called.
func promised(text string, offer audience.Offer) []Warning {
	var out []Warning
	extra := func(value string) {
		out = append(out, Warning{NotOffered, value, fmt.Sprintf("Metinde var ama teklifte yok: %s", value)})
	}
	sameHalf := halfIsFifty(text, offer)
	said, saidWords, text := bundlesIn(inWords(withoutTheCode(text, offer.Code)))
	discount := offer.Discount
	if offer.Code != "" {
		// Only where it is called a code: "KARGO BEDAVA" stays a promise.
		discount = calledACode(offer.Code).ReplaceAllString(discount, ",")
	}
	offered, offeredWords, rest := bundlesIn(inWords(discount + " . " + offer.Ends))
	for _, kind := range said {
		if offeredWords[kind] == "" {
			extra(saidWords[kind])
		}
	}
	for _, kind := range offered {
		if saidWords[kind] == "" {
			out = append(out, left(offeredWords[kind]))
		}
	}

	compare := func(in, meant string) {
		switch {
		case in != "" && meant == "":
			extra(strings.TrimRight(in, "!."))
		case in == "" && meant != "" && hasNumbers(offer.Discount):
			out = append(out, left(meant))
		}
	}
	compare(oneOf(text, free), oneOf(rest, free))
	if !sameHalf {
		compare(oneOf(text, half), oneOf(rest, half))
	}
	// An offer with a gift is said by any word about one.
	switch {
	case !audience.Mentioned(rest, "hediye"):
		compare(oneOf(text, gift), "")
	case !audience.Mentioned(text, "hediye"):
		compare("", "hediye")
	}
	return out
}

// inWords prepares a text for the words of this file, and the offer in the
// same way: what is the same in both has to look the same. Neither has its
// amounts and days any more, nor a gift that is only the discount.
func inWords(text string) string {
	// A # that is there already, "#hediyeniz" or one that Compare has put in
	// the place of a telephone number, is no amount.
	text = strings.ReplaceAll(text, "#", ",")
	text = ownGift.ReplaceAllStringFunc(audience.WithoutAmounts(text), func(found string) string {
		if strings.Contains(strings.ToLower(found), " çek") {
			return found // a voucher is something else than the discount
		}
		return "#"
	})
	return giftAtTheEnd.ReplaceAllString(audience.WithoutDays(text), "${1}. ")
}

// withoutTheCode returns a text without the code of the offer. A code can be a
// word of a promise, "KARGO BEDAVA! Kod: BEDAVA": where the text says of one of
// them that it is the code, the others are words. Where it says so of none,
// "KARGO BEDAVA! BEDAVA ile alın", one of them is.
func withoutTheCode(text, code string) string {
	if code == "" {
		return text
	}
	if called := calledACode(code); called.MatchString(text) {
		return called.ReplaceAllString(text, ",")
	}
	return strings.Replace(text, code, ",", 1)
}

// calledACode finds the code of an offer where the words around it say that it is
// one, in any case of its letters: "kod: BEDAVA", "bedava koduyla". What follows
// "kodla" or "koduyla" is something else. "(?i)" does not know that İ and ı are an i.
func calledACode(code string) *regexp.Regexp {
	letters := strings.NewReplacer("i", "[iıİ]", "ı", "[iıİ]", "İ", "[iıİ]", "I", "[iıİ]").Replace(regexp.QuoteMeta(code))
	return regexp.MustCompile(`(?i)kod(?:u[mn](?:uz)?)?u?[:"“ ]*` + letters + `|` + letters + `["”]? kod`)
}

// hasNumbers says whether a discount has a number, a bundle or a half to look
// for. One without is looked for in its own words, as a whole.
func hasNumbers(discount string) bool {
	kinds, _, _ := bundlesIn(inWords(discount))
	return len(kinds) > 0 || oneOf(discount, half) != "" || len(audience.OfferValues(audience.Offer{Discount: discount})) > 0
}

// halfIsFifty says whether the text and the offer say the same half, one as
// "%50" and the other as "yarı fiyat".
func halfIsFifty(text string, offer audience.Offer) bool {
	return oneOf(text, half) != "" && audience.Holds(audience.OfferValues(offer), "%50") ||
		oneOf(offer.Discount, half) != "" && audience.Holds(audience.OfferValues(audience.Offer{Discount: text}), "%50")
}

func oneOf(text string, words []string) string {
	for _, w := range words {
		if audience.Mentioned(text, w) {
			return w
		}
	}
	return ""
}
