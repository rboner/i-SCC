// Package catalog holds the fixed values a customer attribute or an event can
// have. The seed writes only these values, and the rules that select an
// audience accept only these values.
package catalog

import (
	"strings"
	"unicode"
)

// Version changes whenever a value or a synonym below is added, removed or
// renamed. A stored answer of the model is reused only for the catalogue it
// was made for.
const Version = "2"

// The fields that have a list of values.
const (
	City        = "city"
	Category    = "category"
	LoyaltyTier = "loyalty_tier"
	Language    = "language"
)

// Cities are the values of customers.city.
var Cities = []string{
	"İstanbul", "Ankara", "İzmir", "Bursa", "Antalya",
	"Adana", "Konya", "Gaziantep", "Kayseri", "Eskişehir",
}

// Categories are the values of customer_events.category.
var Categories = []string{"elektronik", "giyim", "ayakkabı", "ev ve yaşam", "kozmetik", "spor"}

// LoyaltyTiers are the values of customers.loyalty_tier, lowest first.
var LoyaltyTiers = []string{"standard", "silver", "gold", "platinum"}

// Languages are the values of customers.language.
var Languages = []string{"tr", "en"}

// synonyms are the other names a brief may use for a value. A spelling that
// differs only in case or in Turkish letters ("Istanbul", "ESKISEHIR") needs
// no line here: Resolve sees through that by itself.
//
// A label that could mean a value but does not name it stays out, on purpose:
// "sadık müşteri" is not a loyalty tier, and the model has to report it as
// unclear and not pick a tier for it.
var synonyms = map[string]map[string][]string{
	City: {
		"Gaziantep": {"Antep"},
	},
	Category: {
		"elektronik":  {"teknoloji"},
		"giyim":       {"kıyafet", "giysi"},
		"ev ve yaşam": {"ev & yaşam", "ev yaşam"},
	},
	LoyaltyTier: {
		"standard": {"standart"},
		"silver":   {"gümüş"},
		"gold":     {"altın"},
		"platinum": {"platin"},
	},
	Language: {
		"tr": {"Türkçe"},
		"en": {"İngilizce"},
	},
}

// Fields returns the fields that have a list of values, in a fixed order.
func Fields() []string {
	return []string{City, Category, LoyaltyTier, Language}
}

// Values returns the values of a field, or nil when the field has no list.
func Values(field string) []string {
	switch field {
	case City:
		return Cities
	case Category:
		return Categories
	case LoyaltyTier:
		return LoyaltyTiers
	case Language:
		return Languages
	}
	return nil
}

// Synonyms returns the other names of one value of a field. The prompt for
// the model lists them next to the value, so the model and the validator read
// the same catalogue.
func Synonyms(field, value string) []string {
	return synonyms[field][value]
}

// Resolve returns the value of the field that text names: the value itself,
// one of its synonyms, or either of them in another case or without Turkish
// letters. ok is false when text names no value of that field. Nothing is
// guessed: text that is merely close to a value does not resolve.
func Resolve(field, text string) (value string, ok bool) {
	want := fold(text)
	if want == "" {
		return "", false
	}
	for _, value := range Values(field) {
		if fold(value) == want {
			return value, true
		}
		for _, synonym := range synonyms[field][value] {
			if fold(synonym) == want {
				return value, true
			}
		}
	}
	return "", false
}

// fold brings two spellings of one name to one form: lower case, the four
// Turkish forms of the letter i as one, the other Turkish letters as their
// plain neighbours, and every run of space as one space. A mark that stands
// alone is dropped: some programs write "İ" as an I and a separate dot, and
// lower case then gives an i followed by that dot.
func fold(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		switch r {
		case 'İ', 'I', 'ı', 'i':
			r = 'i'
		case 'Ş', 'ş':
			r = 's'
		case 'Ğ', 'ğ':
			r = 'g'
		case 'Ü', 'ü':
			r = 'u'
		case 'Ö', 'ö':
			r = 'o'
		case 'Ç', 'ç':
			r = 'c'
		case 'Â', 'â':
			r = 'a'
		default:
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}
