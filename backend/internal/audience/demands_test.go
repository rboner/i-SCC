package audience

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/segment"
)

const (
	twoYears = `{"id":"c3","type":"event","event":"purchase","operator":"happened","within_days":730,"min_count":null,"category":null}`
	oneYear  = `{"id":"c3","type":"event","event":"purchase","operator":"happened","within_days":365,"min_count":null,"category":null}`
	aged     = `{"id":"c7","type":"number","field":"age","operator":"at_least","value":30}`
)

// The brief has a city, a tier, a window that is too long and a phrase that a
// person has to decide about. The first answer has up to three mistakes, in every
// combination. A correction that is right is taken, and one that drops a demand,
// brings in another one or settles what was open is not.
func TestCorrectionsOfEveryKind(t *testing.T) {
	t.Run("a city of the catalogue", func(t *testing.T) { correctionsOfEveryKind(t, konya) })
	t.Run("a city that was made up", func(t *testing.T) {
		correctionsOfEveryKind(t, strings.Replace(konya, "Konya", "Atlantis", 1))
	})
}

func correctionsOfEveryKind(t *testing.T, where string) {
	const brief = "Konya'da yaşayan silver üyelere, son 2 yılda alışveriş yapanlara ve sadık müşterilere duyuralım."
	const city, tier, window, open = 0, 1, 2, 3
	truth := written(t, "filtered", all(where, silver, oneYear), p("Konya'da yaşayan", "c1"), p("silver üyelere", "c2"),
		p("son 2 yılda alışveriş yapanlara", "c3"), Phrase{Text: "sadık müşterilere", Verdict: Unclear})
	right := func() answer {
		a, rule := truth, *truth.Rule
		rule.Conditions = slices.Clone(rule.Conditions)
		a.Rule, a.Criteria = &rule, clonePhrases(a.Criteria)
		return a
	}
	drop := func(a *answer, id string) {
		a.Rule.Conditions = slices.DeleteFunc(a.Rule.Conditions, func(c segment.Condition) bool { return c.ID == id })
	}
	give := func(a *answer, condition string) {
		a.Rule.Conditions = append(a.Rule.Conditions, written(t, "filtered", all(condition)).Rule.Conditions...)
	}
	asks := func(text, id string) Phrase {
		return Phrase{Text: text, Role: RoleAudience, Verdict: Mapped, ConditionIDs: []string{id}}
	}
	type change struct {
		what string
		do   func(a *answer)
	}
	quote := func(i int, text string) func(a *answer) { return func(a *answer) { a.Criteria[i].Text = text } }
	const (
		tooLong    = "the window is too long"
		misquoted  = "the window is misquoted"
		otherWords = "the window is quoted in other words"
		oneID      = "the city has two conditions with one id"
	)
	mistakes := []change{
		{tooLong, func(a *answer) { drop(a, "c3"); give(a, twoYears) }},
		{"the city is misquoted", quote(city, "Konya'daa yaşayan")},
		{"the city is quoted in other words", quote(city, "Konyalı")},
		{"the tier is misquoted", quote(tier, "silver üyeleree")},
		{misquoted, quote(window, "son 2 yılda alışverş yapanlara")},
		{otherWords, quote(window, "iki yıldır alanlar")},
		{"the open phrase is misquoted", quote(open, "sadık müşterilerimize")},
		{"the tier has no condition", func(a *answer) { drop(a, "c2"); a.Criteria[tier].ConditionIDs = nil }},
		{"the tier points to nothing", func(a *answer) { drop(a, "c2"); a.Criteria[tier].ConditionIDs = []string{"c9"} }},
		{oneID, func(a *answer) { a.Rule.Conditions[0].ID = "c2"; a.Criteria[city].ConditionIDs = []string{"c2"} }},
		{"a phrase about something else points to the city", func(a *answer) {
			a.Criteria = append(a.Criteria, Phrase{Text: "duyuralım", Role: RoleOther, Verdict: Mapped, ConditionIDs: []string{"c1"}})
		}},
	}
	// Last, because it moves the others.
	const cityWithout, cityOffer = "the city has no phrase", "the city's phrase is an offer"
	mistakes = append(mistakes,
		change{"the city's phrase has no condition", func(a *answer) { a.Criteria[city].ConditionIDs = nil }},
		change{cityOffer, func(a *answer) { a.Criteria[city].Role = RoleOffer }},
		change{cityWithout, func(a *answer) { a.Criteria = slices.Delete(a.Criteria, city, city+1) }})
	open2 := func(i int) func(a *answer) {
		return func(a *answer) { a.Criteria[i].Verdict, a.Criteria[i].ConditionIDs = Unsupported, nil }
	}
	taken := []change{
		{"right", func(*answer) {}},
		{"right, with other ids", func(a *answer) {
			for i := range a.Rule.Conditions {
				a.Rule.Conditions[i].ID = "x" + a.Rule.Conditions[i].ID
				a.Criteria[i].ConditionIDs = []string{"x" + a.Criteria[i].ConditionIDs[0]}
			}
		}},
		{"right, the other way round", func(a *answer) { slices.Reverse(a.Rule.Conditions); slices.Reverse(a.Criteria) }},
		{"the window is given up", func(a *answer) { drop(a, "c3"); open2(window)(a) }},
		{"the window is given up, the other way round", func(a *answer) { drop(a, "c3"); open2(window)(a); slices.Reverse(a.Criteria) }},
	}
	refused := []change{
		{"the city is gone", func(a *answer) { drop(a, "c1"); a.Criteria = slices.Delete(a.Criteria, city, city+1) }},
		{"the city is gone, and its phrase asks for the tier", func(a *answer) { drop(a, "c1"); a.Criteria[city].ConditionIDs = []string{"c2"} }},
		{"the city is another one", func(a *answer) { a.Rule.Conditions[0].Values = []string{"Bursa"} }},
		{"the city asks for an age too", func(a *answer) { give(a, aged); a.Criteria[city].ConditionIDs = []string{"c1", "c7"} }},
		{"the tier asks for an age too", func(a *answer) { give(a, aged); a.Criteria[tier].ConditionIDs = []string{"c2", "c7"} }},
		{"the window asks for an age too", func(a *answer) { give(a, aged); a.Criteria[window].ConditionIDs = []string{"c3", "c7"} }},
		{"the window became an age", func(a *answer) { drop(a, "c3"); give(a, aged); a.Criteria[window].ConditionIDs = []string{"c7"} }},
		{"the window became the city", func(a *answer) { drop(a, "c3"); a.Criteria[window].ConditionIDs = []string{"c1"} }},
		{"the window is gone", func(a *answer) { drop(a, "c3"); a.Criteria = slices.Delete(a.Criteria, window, window+1) }},
		{"the window is about something else", func(a *answer) {
			drop(a, "c3")
			a.Criteria[window] = Phrase{Text: a.Criteria[window].Text, Role: RoleOther, Verdict: Mapped}
		}},
		{"the window is gone, and an age came in", func(a *answer) {
			drop(a, "c3")
			give(a, aged)
			a.Criteria[window] = asks("duyuralım", "c7")
		}},
		{"the open phrase is gone", func(a *answer) { a.Criteria = a.Criteria[:open] }},
		{"the open phrase asks for the city", func(a *answer) { a.Criteria[open] = asks(a.Criteria[open].Text, "c1") }},
		{"the open phrase asks for an age", func(a *answer) { give(a, aged); a.Criteria[open] = asks(a.Criteria[open].Text, "c7") }},
		{"the city is open, and the open phrase asks for it", func(a *answer) {
			open2(city)(a)
			a.Criteria[open] = asks(a.Criteria[open].Text, "c1")
		}},
	}
	corrected := map[string]answer{}
	for _, c := range slices.Concat(taken, refused) {
		second := right()
		c.do(&second)
		if _, again := check(second, brief); len(again) > 0 {
			t.Fatalf("%s has mistakes of its own: %v", c.what, again)
		}
		corrected[c.what] = second
	}
	n := 0
	try := func(did []change) {
		first, names := right(), []string{}
		for _, m := range did {
			m.do(&first)
			names = append(names, m.what)
		}
		has := func(what string) bool { return slices.Contains(names, what) }
		_, faults := check(first, brief)
		if len(faults) == 0 {
			t.Fatalf("%v is no mistake", names)
		}
		judge := func(c change, take bool) {
			n++
			if why := overreach(first, corrected[c.what], faults); (why == "") != take {
				t.Errorf("after %s: %s: %q; want it taken: %t", strings.Join(names, ", "), c.what, why, take)
			}
		}
		for i, c := range taken {
			switch {
			case has(oneID) && where != konya, i >= 3 && has(otherWords):
				// In doubt it is refused: nobody can say which of two
				// conditions with one id is the made-up one, or that an open
				// phrase is the one that had other words.
			default:
				judge(c, i < 3 || has(tooLong) || has(misquoted))
			}
		}
		for _, c := range refused {
			switch {
			case c.what == "the city is gone" && (has(cityWithout) || has(cityOffer)) && where == konya:
				// Nobody asked for the city, so it may go.
			case strings.HasSuffix(c.what, "phrase asks for it") && where != konya:
				// The city was made up, so a person is asked about both.
			case c.what == "the open phrase asks for the city" && where != konya:
			default:
				judge(c, false)
			}
		}
	}
	about := func(m change) string {
		return strings.TrimSuffix(strings.Fields(m.what)[1], "'s") + fmt.Sprint(strings.Contains(m.what, "quoted"))
	}
	for i, a := range mistakes {
		try([]change{a})
		for j, b := range mistakes[:i] {
			if about(a) == about(b) {
				continue // one phrase is misquoted in one way
			}
			try([]change{b, a})
			for _, c := range mistakes[:j] {
				if about(c) != about(a) && about(c) != about(b) {
					try([]change{c, b, a})
				}
			}
		}
	}
	if n < 5000 {
		t.Errorf("only %d corrections", n)
	}
}

// Single corrections that were judged wrong once.
func TestADemandIsNotLostInACorrection(t *testing.T) {
	const visits = `{"id":"c1","type":"event","event":"visit","operator":"happened","within_days":730,"min_count":null,"category":null}`
	visited, spoiled := strings.Replace(visits, "730", "365", 1), strings.Replace(silver, "silver", "elmas", 1)
	buys := `{"id":"c4","type":"event","event":"purchase","operator":"happened","within_days":30,"min_count":null,"category":"elmas"}`
	boughtIn := func(condition, id, category string) string {
		return strings.NewReplacer(`"c3"`, `"`+id+`"`, `"category":null`, `"category":"`+category+`"`).Replace(condition)
	}
	days := func(id, n string) string {
		return strings.NewReplacer(`"c3"`, `"`+id+`"`, "365", n).Replace(oneYear)
	}
	cities := func(names string) string { return strings.Replace(konya, `"Konya"`, names, 1) }
	open := func(text string) Phrase { return Phrase{Text: text, Verdict: Unclear} }
	buyers := p("son 2 yılda alışveriş yapanlara", "c3")
	for what, c := range map[string]struct {
		brief         string
		first, second answer
		want          Outcome
	}{
		"a city goes with the window of another phrase": {"Konya'daki, son 2 yılda alışveriş yapanlara",
			written(t, "filtered", all(konya, twoYears), p("Konyalı", "c1"), buyers),
			written(t, "filtered", all(oneYear), buyers), Unusable},
		"the city asks for a tier in the place of the window": {"Konya'daki, son 2 yılda alışveriş yapanlara",
			written(t, "filtered", all(konya, twoYears), p("Konya'dakii", "c1"), p("son 2 yılda alışveriş yapanlarra", "c3")),
			written(t, "filtered", all(konya, silver), p("Konya'daki", "c1", "c2")), Unusable},
		"another phrase and its tier in the place of the window": {"Konya'daki silver üyelere, son 2 yılda alışveriş yapanlara",
			written(t, "filtered", all(konya, twoYears), p("Konya'daki", "c1"), p("iki yıldır alanlar", "c3")),
			written(t, "filtered", all(konya, silver), p("Konya'daki", "c1"), p("silver üyelere", "c2")), Unusable},
		"quoted in other words, and the window is left out": {"Konya'dan son 2 yılda alanlara",
			written(t, "filtered", all(konya, twoYears), p("Konyalı alıcılara", "c1", "c3")),
			written(t, "filtered", all(konya), p("Konya'dan son 2 yılda alanlara", "c1")), Unusable},
		"one of two windows is left out": {"son 2 yılda siteye girip alışveriş yapanlara",
			written(t, "filtered", all(visits, twoYears), p("son 2 yılda siteye girip alışveriş yapanlara", "c1", "c3")),
			written(t, "filtered", all(visited), p("son 2 yılda siteye girip alışveriş yapanlara", "c1")), Unusable},
		"one of two windows of a kind is left out": {"son 2 yılda ayakkabı ve kozmetik alanlara",
			written(t, "filtered", all(boughtIn(twoYears, "c1", "ayakkabı"), boughtIn(twoYears, "c3", "kozmetik")), p("son 2 yılda ayakkabı ve kozmetik alanlara", "c1", "c3")),
			written(t, "filtered", all(boughtIn(oneYear, "c1", "ayakkabı")), p("son 2 yılda ayakkabı ve kozmetik alanlara", "c1")), Unusable},
		"another phrase asks for the city, and is about the tier now": {"Konya'da olanlara, silver üyelere, Konya'da son 2 yılda alanlara",
			written(t, "filtered", all(konya, silver, twoYears), p("Konya'daa olanlara", "c1"), p("silver üyelere", "c2"), p("Konya'da son 2 yılda alanlara", "c1", "c3")),
			written(t, "filtered", all(silver), p("Konya'da olanlara", "c2"), p("silver üyelere", "c2"), open("Konya'da son 2 yılda alanlara")), Unusable},
		"the condition without an id is another one": {"Konya'daki silver üyelere",
			written(t, "filtered", all(konya, strings.Replace(silver, `"c2"`, `""`, 1)), p("Konya'daki", "c1"), p("silver üyelere", "")),
			written(t, "filtered", all(konya, strings.Replace(silver, "silver", "gold", 1)), p("Konya'daki", "c1"), p("silver üyelere", "c2")), Unusable},
		"two phrases ask for what the other one did": {"Konya'daki silver üyelere, sadık müşterilere",
			written(t, "filtered", all(konya, silver), p("Konya'daki", "c1"), p("silver üyelere", "c2"), open("sadk müşterilere")),
			written(t, "filtered", all(konya, silver), p("Konya'daki", "c2"), p("silver üyelere", "c1"), open("sadık müşterilere")), Unusable},
		"the window became the one of another phrase": {"son 30 günde alanlara, son 2 yılda alanlara",
			written(t, "filtered", all(days("c1", "30"), twoYears), p("son 30 günde alanlara", "c1"), p("son 2 yılda alanlara", "c3")),
			written(t, "filtered", all(days("c1", "30")), p("son 30 günde alanlara", "c1"), p("son 2 yılda alanlara", "c1")), Unusable},
		"a window that was right has another number": {"Konya'daki, son 30 günde alanlara",
			written(t, "filtered", all(konya, days("c3", "30")), p("Konyadaki", "c1"), p("son 30 günde alanlara", "c3")),
			written(t, "filtered", all(konya, days("c3", "300")), p("Konya'daki", "c1"), p("son 30 günde alanlara", "c3")), Unusable},
		"a window without an id has another number": {"son 30 günde alanlara",
			written(t, "filtered", all(days("", "30")), p("son 30 günde alanlara", "")),
			written(t, "filtered", all(days("c3", "300")), p("son 30 günde alanlara", "c3")), Unusable},
		"a window with the id of another one has another number": {"Konya'daki, son 30 günde alanlara",
			written(t, "filtered", all(konya, days("c1", "30")), p("Konya'daki", "c1"), p("son 30 günde alanlara", "c1")),
			written(t, "filtered", all(konya, days("c3", "300")), p("Konya'daki", "c1"), p("son 30 günde alanlara", "c3")), Unusable},
		"a window nobody asked for, and a phrase is open now": {"Konya'daki, son 2 yılda alışveriş yapanlara",
			written(t, "filtered", all(konya, twoYears), p("Konya'daki", "c1")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("son 2 yılda alışveriş yapanlara")), NeedsDecision},
		"a window nobody asked for is gone": {"Konya'daki, son 2 yılda alışveriş yapanlara",
			written(t, "filtered", all(konya, twoYears), p("Konya'daki", "c1")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1")), Unusable},
		"an event nobody asked for is gone": {"Konya'da son 20 günde en az 3 kez alanlara yazalım.",
			written(t, "filtered", all(konya, bought), p("Konya'da son 20 günde en az 3 kez alanlara", "c1")),
			written(t, "filtered", all(konya), p("Konya'da son 20 günde en az 3 kez alanlara", "c1")), Unusable},
		"a phrase without a condition is gone, and another one has its words": {"Konya'daki silver üyelere duyuralım.",
			written(t, "filtered", all(konya), p("Konya'daki silver üyelere", "c1"), p("silver üyelere")),
			written(t, "filtered", all(konya), p("Konya'daki silver üyelere", "c1")), Unusable},
		"a phrase without a condition asks for nothing": {"Konya'daki kampanya",
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("kampanya")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "kampanya", Role: RoleOther}), Ready},
		"the least number of times goes with the window": {"son 2 yılda en az 3 kez alanlara",
			written(t, "filtered", all(strings.Replace(twoYears, `"min_count":null`, `"min_count":3`, 1)), p("son 2 yılda en az 3 kez alanlara", "c3")),
			written(t, "filtered", all(oneYear), p("son 2 yılda en az 3 kez alanlara", "c3")), Unusable},
		"the least number of times stays": {"son 2 yılda en az 3 kez alanlara",
			written(t, "filtered", all(strings.Replace(twoYears, `"min_count":null`, `"min_count":3`, 1)), p("son 2 yılda en az 3 kez alanlara", "c3")),
			written(t, "filtered", all(strings.Replace(oneYear, `"min_count":null`, `"min_count":3`, 1)), p("son 2 yılda en az 3 kez alanlara", "c3")), Ready},
		"who did not buy has no least number": {"son 20 günde almayanlara",
			written(t, "filtered", all(strings.NewReplacer("730", "20", `"happened"`, `"not_happened"`, `"min_count":null`, `"min_count":1`).Replace(twoYears)), p("son 20 günde almayanlara", "c3")),
			written(t, "filtered", all(strings.NewReplacer("730", "20", `"happened"`, `"not_happened"`).Replace(twoYears)), p("son 20 günde almayanlara", "c3")), Ready},
		"a text about something else became a tone": {"Konya'daki müşterilere, acele edelim",
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "acele edlim", Role: RoleOther}),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "acele edelim", Role: RoleTone}), Unusable},
		"a tier by its other name": {"Konya'daki gümüş üyelere yazalım.",
			written(t, "filtered", all(konya, silver), p("Konya'daki gümüş üyelere", "c1")),
			written(t, "filtered", all(konya), p("Konya'daki gümüş üyelere", "c1")), Unusable},
		"a tier, and only the right quotation has its word": {"Konya'daki silver üyelere yazalım.",
			written(t, "filtered", all(konya, silver), p("Konya'daki silvr üyelere", "c1")),
			written(t, "filtered", all(konya), p("Konya'daki silver üyelere", "c1")), Unusable},
		"a category nobody asked for is gone": {"Konya'da kozmetik alanlara yazalım.",
			written(t, "filtered", all(konya, boughtIn(oneYear, "c3", "kozmetik")), p("Konya'da kozmetik alanlara", "c1")),
			written(t, "filtered", all(konya), p("Konya'da kozmetik alanlara", "c1")), Unusable},
		"a category that the brief does not have is gone": {"Konya'dakilere yazalım.",
			written(t, "filtered", all(konya, boughtIn(oneYear, "c3", "kozmetik")), p("Konya'dakilere", "c1")),
			written(t, "filtered", all(konya), p("Konya'dakilere", "c1")), Ready},
		"a city is lost to everyone": {"Konya'daki herkese duyuralım.",
			written(t, "everyone", all(konya), p("Konya'daki herkese", EveryoneID)),
			written(t, "everyone", "null", p("Konya'daki herkese", EveryoneID)), Unusable},
		"a rule that everyone does not need": {"Herkese duyuralım.",
			written(t, "everyone", all(konya), p("Herkese", EveryoneID)),
			written(t, "everyone", "null", p("Herkese", EveryoneID)), Ready},
		"a new tone hides unused text": {"Konya'daki silver üyelere, pazartesi sabahı yazalım.",
			written(t, "filtered", all(konya, silver), p("Konya'daki silver üyelere", "c1")),
			written(t, "filtered", all(konya, silver), p("Konya'daki silver üyelere", "c1", "c2"), Phrase{Text: "pazartesi sabahı", Role: RoleTone}), Unusable},
		"a tier nobody asked for became something else": {"Konya'daki silver üyelere",
			written(t, "filtered", all(konya, silver), p("Konya'daki", "c1")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "silver üyelere", Role: RoleOther}), Unusable},
		"a phrase about the channel is about the tone now": {"Konya'dakilere SMS atalım",
			written(t, "filtered", all(konya), p("Konya'dakilre", "c1"), Phrase{Text: "SMS atalım", Role: RoleChannel}),
			written(t, "filtered", all(konya), p("Konya'dakilere", "c1"), Phrase{Text: "SMS atalım", Role: RoleTone}), Unusable},
		"a made-up value, and an offer has its words": {"Konya'daki müşterilere elmas fırsatı",
			written(t, "filtered", all(konya, spoiled), p("Konya'daki", "c1"), Phrase{Text: "elmas fırsatı", Role: RoleOffer, ConditionIDs: []string{"c2"}}),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "elmas fırsatı", Role: RoleOffer}), Unusable},
		"a demand behind a pointer to nothing": {"Konya'daki silver üyelere duyuralım.",
			written(t, "filtered", all(konya, silver), p("Konya'daki silver üyelere", "c1", "c9")),
			written(t, "filtered", all(konya), p("Konya'daki silver üyelere", "c1")), Unusable},
		"a pointer to nothing is gone": {"Konya'daki silver üyelere duyuralım.",
			written(t, "filtered", all(konya), p("Konya'daki silver üyelere", "c1", "c9")),
			written(t, "filtered", all(konya), p("Konya'daki silver üyelere", "c1")), Unusable},
		"a phrase that names its window twice": {"son 2 yılda alışveriş yapanlara",
			written(t, "filtered", all(twoYears), p("son 2 yılda alışveriş yapanlara", "c3", "c3")),
			written(t, "filtered", all(oneYear), buyers), Ready},
		"a condition that nobody asked for": {"Konya'daki silver üyelere duyuralım.",
			written(t, "filtered", all(konya, silver), p("Konya'daki silver üyelere", "c1")),
			written(t, "filtered", all(konya), p("Konya'daki silver üyelere", "c1")), Unusable},
		"a demand became a tone": {"Konya'daki silver üyelere duyuralım.",
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("silver üyelere")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "silver üyelere", Role: RoleTone}), Unusable},
		"a tier in the place of a window nobody asked for": {"Konya'da son 2 yılda alışveriş yapanlara",
			written(t, "filtered", all(konya, twoYears), p("Konya'da son 2 yılda alışveriş yapanlara", "c1")),
			written(t, "filtered", all(konya, silver), p("Konya'da son 2 yılda alışveriş yapanlara", "c1", "c2")), Unusable},
		"one refused window became two conditions": {"son 2 yılda alışveriş yapanlara",
			written(t, "filtered", all(twoYears), p("son 2 yılda", "c3"), p("alışveriş yapanlara", "c3")),
			written(t, "filtered", all(oneYear, strings.NewReplacer("365", "300", "c3", "c4").Replace(oneYear)), p("son 2 yılda", "c3"), p("alışveriş yapanlara", "c4")), Unusable},
		"who bought became who did not": {"Konya'daki, son 2 yılda alışveriş yapanlara",
			written(t, "filtered", all(konya, twoYears), p("Konya'daki", "c1"), buyers),
			written(t, "filtered", all(konya, strings.Replace(oneYear, "happened", "not_happened", 1)), p("Konya'daki", "c1"), buyers), Unusable},
		"a misquoted phrase leaves another one its words": {"Konya'dakilere ve silver müşterilere",
			written(t, "filtered", all(konya), p("Konyalı müşterilere", "c1"), p("silver müşterilere")),
			written(t, "filtered", all(konya, silver), p("Konya'dakilere", "c1"), p("silver müşterilere", "c2")), Ready},
		"a made-up value in a window that is right now": {"son 2 yılda bisiklet alanlara",
			written(t, "filtered", all(boughtIn(twoYears, "c3", "bisiklet")), p("son 2 yılda bisiklet alanlara")),
			written(t, "filtered", all(boughtIn(oneYear, "c3", "bisiklet")), p("son 2 yılda bisiklet alanlara", "c3")), NeedsDecision},
		"a phrase about a channel in other words": {"Konya'dakilere SMS atalım",
			written(t, "filtered", all(konya), p("Konya'dakilere", "c1"), Phrase{Text: "esemes", Role: RoleChannel}),
			written(t, "filtered", all(konya), p("Konya'dakilere", "c1"), Phrase{Text: "SMS atalım", Role: RoleChannel}), Ready},
		"one open phrase for two values that nobody asked for": {"elmas üyelere yazalım.",
			written(t, "filtered", all(cities(`"Atlantis"`), spoiled)),
			written(t, "filtered", "null", open("elmas üyelere")), Unusable},
		"both windows are right now": {"son 2 yılda siteye girip alışveriş yapanlara",
			written(t, "filtered", all(visits, twoYears), p("son 2 yılda siteye girip alışveriş yapanlara", "c1", "c3")),
			written(t, "filtered", all(visited, oneYear), p("son 2 yılda siteye girip alışveriş yapanlara", "c1", "c3")), Ready},
		"a made-up value behind the same word": {"elmas üyelere ve elmas alanlara yazalım.",
			written(t, "filtered", all(spoiled, buys), p("elmas üyelere", "c2")),
			written(t, "filtered", all(spoiled, strings.Replace(buys, "elmas", "kozmetik", 1)), p("elmas üyelere", "c2"), p("elmas alanlara", "c4")), Unusable},
		"two made-up values the other way round": {"Atlantis ve Gotham'daki üyelere yazalım.",
			written(t, "filtered", all(cities(`"Atlantis","Gotham"`))),
			written(t, "filtered", all(cities(`"Gotham","Atlantis"`)), p("Atlantis ve Gotham'daki", "c1")), NeedsDecision},
		"a made-up value, and its open phrase was misquoted": {"Konya'daki elmas üyelere yazalım.",
			written(t, "filtered", all(konya, spoiled), p("Konya'daki", "c1"), open("elmas üyelre")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("elmas üyelere")), NeedsDecision},
	} {
		if result, _, _, err := understand(t, c.brief, text(t, c.first), text(t, c.second)); err != nil || result.Outcome != c.want {
			t.Errorf("%s: %s, %q, %v; want %s", what, result.Outcome, result.Problems, err, c.want)
		}
	}
}

// A group whose condition the model forgot may become "something else" in the
// correction. The rule is for more people then, so the person is told which words
// say nothing about the audience any more.
func TestAGroupThatBecameSomethingElseIsTold(t *testing.T) {
	first := written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("silver üyelere"))
	second := written(t, "filtered", all(konya), p("Konya'daki", "c1"), Phrase{Text: "silver üyelere", Role: RoleOther})
	result, _, _, err := understand(t, "Konya'daki silver üyelere duyuralım.", text(t, first), text(t, second))
	told := slices.ContainsFunc(result.Reading.Warnings, func(w Warning) bool { return w.Kind == OtherText && w.Value == "silver üyelere" })
	if err != nil || result.Outcome != Ready || !told {
		t.Errorf("%s, %+v, %v; want the words told", result.Outcome, result.Reading.Warnings, err)
	}
}
