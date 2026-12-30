package audience

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// warnings are the checks 6 to 9: what a person should have seen, and what
// is no reason to stop.
func warnings(r Reading, brief string) []Warning {
	out := slices.Concat(aboutText(r, brief), aboutOffer(r, brief))
	if r.Segment.Rule == nil {
		return out
	}
	for _, c := range r.Segment.Rule.Conditions {
		out = append(out, aboutNumbers(r, c)...)
	}
	// 9. Two events that look like an abandoned cart and are not one.
	if segment.HasCartPair(r.Segment.Rule) {
		out = append(out, Warning{Kind: CartPair, Text: "“Sepete ekledi” ile “satın almadı” birlikte: sepeti terk edenlerden farklı kişileri seçer. " +
			"Daha önce alışveriş yapıp sonra sepetini yeniden dolduran müşteri bu kuralda yok."})
	}
	return out
}

// aboutText is check 6: what no phrase takes, and what was taken as something
// else.
func aboutText(r Reading, brief string) []Warning {
	var out []Warning
	var every []string
	for _, p := range r.Phrases {
		every = append(every, p.Text)
	}
	for _, stretch := range unused(brief, every) {
		out = append(out, Warning{Kind: UnusedText, Value: stretch, Text: fmt.Sprintf("Brief'in bu parçası kullanılmadı: “%s”", stretch)})
	}
	for _, p := range r.Phrases {
		if p.Role == RoleOther {
			out = append(out, Warning{Kind: OtherText, Value: p.Text, Text: fmt.Sprintf("Bu ifade kitle, teklif, ton ya da kanal sayılmadı: “%s”", p.Text)})
		}
	}
	return out
}

// aboutOffer is check 7: the offer against the brief. A value that stands only
// inside a phrase about the audience says who gets the message, not what is
// offered.
func aboutOffer(r Reading, brief string) []Warning {
	var out []Warning
	var audience []string
	for _, p := range r.Phrases {
		if p.Role == RoleAudience {
			audience = append(audience, p.Text)
		}
	}
	offered := offerValues(r.Offer)
	for _, value := range offers(outside(brief, audience)) {
		if !holds(offered, value) {
			out = append(out, Warning{Kind: OfferMissing, Value: value, Text: fmt.Sprintf("Brief'te geçiyor ama teklifte yok: %s", value)})
		}
	}
	inBrief := offers(brief)
	for _, value := range offered {
		if !holds(inBrief, value) && !standsIn(brief, value) {
			out = append(out, Warning{Kind: OfferInvented, Value: value, Text: fmt.Sprintf("Teklifte var ama brief'te geçmiyor: %s", value)})
		}
	}
	return out
}

// aboutNumbers is check 8: the numbers of a condition stand in one of its
// phrases.
func aboutNumbers(r Reading, c segment.Condition) []Warning {
	var out []Warning
	said := map[int64]bool{}
	for _, p := range r.Phrases {
		if p.Role == RoleAudience && slices.Contains(p.ConditionIDs, c.ID) {
			for n := range numbers(p.Text) {
				said[n] = true
			}
		}
	}
	assumed := func(what string, n int64) {
		if !said[n] {
			out = append(out, Warning{Kind: AssumedNumber, ConditionID: c.ID, Value: fmt.Sprint(n),
				Text: fmt.Sprintf("Sistem varsaydı, bağlı ifadede yok: %s %d", what, n)})
		}
	}
	switch {
	case c.WindowAssumed:
		out = append(out, Warning{Kind: AssumedWindow, ConditionID: c.ID, Value: fmt.Sprint(*c.WithinDays),
			Text: fmt.Sprintf("Brief süre belirtmiyor, sistem %d gün varsaydı", *c.WithinDays)})
	case c.WithinDays != nil:
		assumed("gün sayısı", int64(*c.WithinDays))
	}
	if c.MinCount != nil && *c.MinCount > 1 {
		assumed("adet", int64(*c.MinCount))
	}
	if c.Value != nil {
		assumed(map[string]string{segment.Age: "yaş", segment.LifetimeSpend: "tutar"}[c.Field], *c.Value)
	}
	return out
}

// offerValues returns the values an offer holds: the percentages and the
// amounts in its words, and its code as it is written. What a code looks
// like is only guessed in a brief, where nothing says which word it is.
func offerValues(o Offer) []string {
	values := offers(o.Discount + " . " + o.Ends)
	if code := strings.TrimSpace(norm.NFC.String(o.Code)); code != "" && !holds(values, code) {
		values = append(values, code)
	}
	return values
}

// holds says whether a value is in a list, written with small letters or
// with capitals.
func holds(list []string, value string) bool {
	return slices.ContainsFunc(list, func(v string) bool { return plain(v) == plain(value) })
}

// standsIn says whether a value stands in a brief as words of their own.
func standsIn(brief, value string) bool {
	text, looked := spell(strings.ToLower(brief)), spell(strings.ToLower(value))
	inWord := func(i int) bool {
		return i >= 0 && i < len(text.letters) && (unicode.IsLetter(text.letters[i]) || unicode.IsDigit(text.letters[i]) || text.letters[i] == '-')
	}
	for i := text.find(looked, 0); i >= 0; i = text.find(looked, i+1) {
		if !inWord(i-1) && !inWord(i+len(looked.letters)) {
			return true
		}
	}
	return false
}

// outside returns a brief without the stretches that some phrases take.
func outside(brief string, phrases []string) string {
	text := spell(brief)
	taken := cover(text, phrases)
	out := slices.Clone(text.original)
	for i, at := range text.at {
		if taken[i] {
			out[at] = '.' // a mark that belongs to no value
		}
	}
	return string(out)
}
