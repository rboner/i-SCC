package segment

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rboner/i-SCC/backend/internal/catalog"
)

// Sentence returns, in Turkish, what a segment selects. The marketer reads
// this and not the words of the model: it is written from the rule that is
// applied, by the same code for every rule. It says what the rule assumes
// without having been told: a window nobody named, that a bound is included,
// that a customer without a city matches no list of cities, and what an
// abandoned cart is.
//
// The segment has to have passed Check. The first line says how the
// conditions are joined, and each further line is one condition.
func Sentence(s Segment, asOf time.Time) string {
	if s.Scope == Everyone {
		return "Bütün müşteriler."
	}
	if s.Rule == nil || len(s.Rule.Conditions) == 0 {
		return "Kural boş: hiçbir koşul yok."
	}
	head := "Aşağıdaki koşulların hepsini sağlayan müşteriler:"
	if s.Rule.Match == Any {
		head = "Aşağıdaki koşullardan en az birini sağlayan müşteriler:"
	}
	lines := []string{head}
	for _, c := range s.Rule.Conditions {
		lines = append(lines, "- "+conditionSentence(c, asOf))
	}
	return strings.Join(lines, "\n")
}

// ConditionSentence is the line of one condition, for a place that shows it
// by itself. The segment it belongs to has to have passed Check.
func ConditionSentence(c Condition, asOf time.Time) string { return conditionSentence(c, asOf) }

func conditionSentence(c Condition, asOf time.Time) string {
	said := ""
	switch {
	case c.Type == Attribute:
		said = attributeSentence(c)
	case c.Type == Number && c.Value != nil:
		said = numberSentence(c)
	case c.Type == Event && c.WithinDays != nil:
		said = eventSentence(c, asOf)
	case c.Type == CartAbandoned && c.WithinDays != nil:
		said = window(c, asOf) + " sepete ürün ekleyip sonrasında satın almayanlar" +
			" (son sepete eklemeden sonra satın alma yok; daha eski bir satın alma kişiyi dışlamaz)"
	}
	if said == "" {
		// Check lets nothing through that ends here. If it ever does, the
		// marketer must not read a sentence that looks complete.
		return "anlaşılamayan koşul (" + c.ID + ")"
	}
	return said
}

// attributeSentence, like the two below, is empty for what the rule language does
// not have.
func attributeSentence(c Condition) string {
	ending := "olanlar"
	if c.Operator == NotIn {
		ending = "olmayanlar"
	}
	switch c.Field {
	case catalog.City:
		return "şehri " + orList(c.Values) + " " + ending + " (şehri kayıtlı olmayan müşteri bu koşula uymaz)"
	case catalog.Language:
		names := make([]string, len(c.Values))
		for i, value := range c.Values {
			names[i] = languageName(value)
		}
		return "dili " + orList(names) + " " + ending
	case catalog.LoyaltyTier:
		return "sadakat seviyesi " + orList(c.Values) + " " + ending
	}
	return ""
}

func numberSentence(c Condition) string {
	bound := "en az"
	if c.Operator == AtMost {
		bound = "en çok"
	}
	switch c.Field {
	case Age:
		return fmt.Sprintf("yaşı %s %d olanlar (%d dahil)", bound, *c.Value, *c.Value)
	case LifetimeSpend:
		return fmt.Sprintf("toplam harcaması %s %s TL olanlar (%s TL dahil)", bound, thousands(*c.Value), thousands(*c.Value))
	}
	return ""
}

func eventSentence(c Condition, asOf time.Time) string {
	where := window(c, asOf)
	if c.Category != "" {
		where += " " + c.Category + " kategorisinde"
	}
	if c.Operator == NotHappened {
		return neverSentence(c.Event, where)
	}
	count := 1
	if c.MinCount != nil {
		count = *c.MinCount
	}
	times := fmt.Sprintf(" en az %d kez", count)
	switch c.Event {
	case Visit:
		return where + times + " ziyaret edenler"
	case CartAdd:
		return where + times + " sepete ürün ekleyenler"
	case Purchase:
		return where + times + " satın alma yapanlar"
	}
	return ""
}

func neverSentence(event, where string) string {
	switch event {
	case Visit:
		return where + " hiç ziyaret etmeyenler"
	case CartAdd:
		return where + " sepete hiç ürün eklemeyenler"
	case Purchase:
		return where + " hiç satın alma yapmayanlar"
	}
	return ""
}

// window says which days a condition looks at: their number, the date of the
// first one, and whether anyone asked for that number.
func window(c Condition, asOf time.Time) string {
	text := fmt.Sprintf("son %d günde (%s ve sonrası", *c.WithinDays, date(WindowStart(asOf, *c.WithinDays)))
	if c.WindowAssumed {
		text += "; süre belirtilmedi, sistem " + strconv.Itoa(DefaultWindowDays) + " gün varsaydı"
	}
	return text + ")"
}

var months = [...]string{
	"Ocak", "Şubat", "Mart", "Nisan", "Mayıs", "Haziran",
	"Temmuz", "Ağustos", "Eylül", "Ekim", "Kasım", "Aralık",
}

// date writes a day as it is read in Turkey: 30 Kasım 2026.
func date(t time.Time) string {
	year, month, day := t.In(zone()).Date()
	return fmt.Sprintf("%d %s %d", day, months[month-1], year)
}

// orList joins names as a Turkish list of alternatives: "A", "A ya da B",
// "A, B ya da C".
func orList(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " ya da " + names[len(names)-1]
}

func languageName(value string) string {
	switch value {
	case "tr":
		return "Türkçe"
	case "en":
		return "İngilizce"
	}
	return value
}

// thousands writes a number with a dot between groups of three digits, as
// amounts are written in Turkey: 5.000.
func thousands(n int64) string {
	digits := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(digit)
	}
	return b.String()
}
