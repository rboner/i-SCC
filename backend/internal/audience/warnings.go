package audience

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

// warnings are the checks 6 to 9: what a person should have seen, and what
// is no reason to stop.
func warnings(r Reading, brief string) []Warning {
	var out []Warning
	var every, audience []string
	for _, p := range r.Phrases {
		every = append(every, p.Text)
		if p.Role == RoleAudience {
			audience = append(audience, p.Text)
		}
	}

	// 6. What no phrase takes, and what was taken as something else.
	for _, stretch := range unused(brief, every) {
		out = append(out, Warning{Kind: UnusedText, Value: stretch, Text: fmt.Sprintf("Brief'in bu parçası kullanılmadı: “%s”", stretch)})
	}
	for _, p := range r.Phrases {
		if p.Role == RoleOther {
			out = append(out, Warning{Kind: OtherText, Value: p.Text, Text: fmt.Sprintf("Bu ifade kitle, teklif, ton ya da kanal sayılmadı: “%s”", p.Text)})
		}
	}

	// 7. The offer against the brief. A value that stands only inside a
	// phrase about the audience says who gets the message, not what is offered.
	offered := offers(strings.Join([]string{r.Offer.Discount, "Kod: " + r.Offer.Code, r.Offer.Ends}, " . "))
	for _, value := range offers(outside(brief, audience)) {
		if !slices.Contains(offered, value) {
			out = append(out, Warning{Kind: OfferMissing, Value: value, Text: fmt.Sprintf("Brief'te geçiyor ama teklifte yok: %s", value)})
		}
	}
	inBrief := offers(brief)
	for _, value := range offered {
		if !slices.Contains(inBrief, value) {
			out = append(out, Warning{Kind: OfferInvented, Value: value, Text: fmt.Sprintf("Teklifte var ama brief'te geçmiyor: %s", value)})
		}
	}

	if r.Segment.Rule == nil {
		return out
	}
	// 8. The numbers of a condition stand in one of its phrases.
	for _, c := range r.Segment.Rule.Conditions {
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
	}

	// 9. Two events that look like an abandoned cart and are not one.
	if segment.HasCartPair(r.Segment.Rule) {
		out = append(out, Warning{Kind: CartPair, Text: "“Sepete ekledi” ile “satın almadı” birlikte: sepeti terk edenlerden farklı kişileri seçer. " +
			"Daha önce alışveriş yapıp sonra sepetini yeniden dolduran müşteri bu kuralda yok."})
	}
	return out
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
