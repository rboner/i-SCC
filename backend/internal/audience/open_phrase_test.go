package audience

import (
	"strings"
	"testing"
)

// An open phrase that was misquoted comes back with other letters. What stands
// for it is a phrase that stands for no other one, or it is gone.
func TestWhatStandsForAnOpenPhrase(t *testing.T) {
	open := func(text string) Phrase { return Phrase{Text: text, Verdict: Unclear} }
	for what, c := range map[string]struct {
		brief         string
		first, second answer
		want          Outcome
	}{
		"mapped, behind one that is still open": {"Konya'daki genç müşterilere ve sadk müşterilere duyuralım.",
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("genç müşterilere"), open("sadık müşterilere")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("genç müşterilere"), p("sadk müşterilere", "c1")), Unusable},
		"mapped, in front of one that is still open": {"Konya'daki sadk müşterilere ve genç müşterilere duyuralım.",
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("sadık müşterilere"), open("genç müşterilere")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("sadk müşterilere", "c1"), open("genç müşterilere")), Unusable},
		"gone, and another one is still open": {"sadık müşterilere ve eski müşterilere",
			written(t, "filtered", "null", open("Sadık müşterilere"), open("eski müşterilere")),
			written(t, "filtered", "null", open("eski müşterilere")), Unusable},
		"still open, behind a mapped one with the same word": {"Konya'daki müşterilere ve sadk müşterilere duyuralım.",
			written(t, "filtered", all(konya), p("Konya'daki müşterilere", "c1"), open("sadık müşterilere")),
			written(t, "filtered", all(konya), p("Konya'daki müşterilere", "c1"), open("sadk müşterilere")), NeedsDecision},
		"two misquoted, and one is gone": {"sadk müşterilere ve esk müşterilere",
			written(t, "filtered", "null", open("sadık müşterilere"), open("eski müşterilere")),
			written(t, "filtered", "null", open("sadk müşterilere")), Unusable},
		"two misquoted, and one is mapped": {"Konya'daki sadk müşterilere ve esk müşterilere",
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("sadık müşterilere"), open("eski müşterilere")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("sadk müşterilere"), p("esk müşterilere", "c1")), Unusable},
	} {
		if result, _, _, err := understand(t, c.brief, text(t, c.first), text(t, c.second)); err != nil || result.Outcome != c.want {
			t.Errorf("%s: %s, %q, %v; want %s", what, result.Outcome, result.Problems, err, c.want)
		}
	}
}

// Two misquoted phrases have a word in common. Their other letters say which is
// which, and not the order in which they come.
func TestTwoMisquotedPhrasesWithOneWord(t *testing.T) {
	const brief = "Konya'daki müşterilere ve sadık müşterilere duyuralım."
	open := func(text string) Phrase { return Phrase{Text: text, Verdict: Unclear} }
	first := written(t, "filtered", all(konya), p("Konya'dakii müşterilere", "c1"), open("sadk müşterilere"))
	for what, c := range map[string]struct {
		second answer
		want   Outcome
	}{
		"right":         {written(t, "filtered", all(konya), p("Konya'daki müşterilere", "c1"), open("sadık müşterilere")), NeedsDecision},
		"right, turned": {written(t, "filtered", all(konya), open("sadık müşterilere"), p("Konya'daki müşterilere", "c1")), NeedsDecision},
		"swapped":       {written(t, "filtered", all(konya), open("Konya'daki müşterilere"), p("sadık müşterilere", "c1")), Unusable},
	} {
		if result, _, _, err := understand(t, brief, text(t, first), text(t, c.second)); err != nil || result.Outcome != c.want {
			t.Errorf("%s: %s, %q, %v; want %s", what, result.Outcome, result.Problems, err, c.want)
		}
	}
}

func TestAWordWithTwoLettersOfElevenChanged(t *testing.T) {
	one := func(quoted string) string {
		return text(t, written(t, "filtered", "null", Phrase{Text: quoted, Verdict: Unclear}))
	}
	if result, _, _, err := understand(t, "müşterilere yazalım.", one("musterilere"), one("müşterilere")); err != nil || result.Outcome != NeedsDecision {
		t.Errorf("%s, %q, %v; want a decision of a person", result.Outcome, result.Problems, err)
	}
}

// A window of two years cannot be written. A phrase that asked for one is given
// up with all it asked for, or has another condition in its place.
func TestAPhraseThatAskedForAnImpossibleCondition(t *testing.T) {
	const brief = "Konya'da son 2 yılda alışveriş yapan silver üyelere"
	years := `{"id":"c3","type":"event","event":"purchase","operator":"happened","within_days":730,"min_count":null,"category":null}`
	year := strings.Replace(years, "730", "365", 1)
	both, tier := "Konya'da son 2 yılda alışveriş yapan", p("silver üyelere", "c2")
	given := Phrase{Text: both, Verdict: Unsupported}
	for what, c := range map[string]struct {
		quoted string
		second answer
		want   Outcome
	}{
		"given up, with the city":     {both, written(t, "filtered", all(silver), given, tier), NeedsDecision},
		"given up, and the city kept": {both, written(t, "filtered", all(konya, silver), given, p("Konya'da", "c1"), tier), Unusable},
		"a shorter window":            {both, written(t, "filtered", all(konya, silver, year), p(both, "c1", "c3"), tier), Ready},
		"the window is left out":      {both, written(t, "filtered", all(konya, silver), p(both, "c1"), tier), Unusable},
		"the city is left out":        {both, written(t, "filtered", all(silver, year), p(both, "c3"), tier), Unusable},
		"misquoted, and the window is left out": {"Konyada son 2 yılda alışveriş yapan",
			written(t, "filtered", all(konya, silver), p(both, "c1"), tier), Unusable},
		"misquoted, and given up": {"Konyada son 2 yılda alışveriş yapan", written(t, "filtered", all(silver), given, tier), NeedsDecision},
	} {
		first := written(t, "filtered", all(konya, silver, years), p(c.quoted, "c1", "c3"), tier)
		if result, _, _, err := understand(t, brief, text(t, first), text(t, c.second)); err != nil || result.Outcome != c.want {
			t.Errorf("%s: %s, %q, %v; want %s", what, result.Outcome, result.Problems, err, c.want)
		}
	}
	// The city was asked for by another phrase too: it stays.
	first := written(t, "filtered", all(konya, years), p("Konya'da", "c1"), p("son 2 yılda alışveriş yapan", "c1", "c3"))
	second := written(t, "filtered", "null", p("Konya'da"), Phrase{Text: "son 2 yılda alışveriş yapan", Verdict: Unsupported})
	second.Criteria[0].Verdict = Unclear
	if result, _, _, err := understand(t, brief, text(t, first), text(t, second)); err != nil || result.Outcome != Unusable {
		t.Errorf("another phrase asks for the city: %s, %v; want the correction refused", result.Outcome, err)
	}
}

// The phrase has other words after the correction, and its condition is right now.
func TestAMisquotedPhraseWithARefusedCondition(t *testing.T) {
	const brief = "Siteye girenlere yazalım, duyuralım."
	visit := `{"id":"c1","type":"event","event":"visit","operator":"happened","within_days":null,"min_count":0,"category":null}`
	right := strings.Replace(visit, `"min_count":0`, `"min_count":null`, 1)
	first := written(t, "filtered", all(visit), p("Ziyaretçilere", "c1"))
	if result, _, _, err := understand(t, brief, text(t, first), text(t, written(t, "filtered", all(right), p("Siteye girenlere", "c1")))); err != nil || result.Outcome != Ready {
		t.Errorf("both are right now: %s, %q, %v; want ready", result.Outcome, result.Problems, err)
	}
	// The phrase is about something else now, and a condition comes in that
	// nobody asked for.
	with := written(t, "filtered", all(konya, visit), p("Siteye", "c1"), p("girenlre", "c1"))
	with.Rule.Conditions[1].ID, with.Criteria[1].ConditionIDs = "c3", []string{"c3"}
	other := written(t, "filtered", all(konya, silver), p("Siteye", "c1", "c2"), Phrase{Text: "girenlere", Role: RoleOther, Verdict: Mapped})
	if result, _, _, err := understand(t, brief, text(t, with), text(t, other)); err != nil || result.Outcome != Unusable {
		t.Errorf("another condition came in: %s, %v; want the correction refused", result.Outcome, err)
	}
}

// Nobody asked for the made-up value in the first answer. A person is asked
// after a correction that gives it a phrase, and after one that leaves the
// phrase open that was open before.
func TestAMadeUpValueIsStillAskedAbout(t *testing.T) {
	const brief = "Konya'daki elmas üyelere ve sadık müşterilere yazalım."
	diamond, atlantis := strings.Replace(silver, "silver", "elmas", 1), strings.Replace(konya, "Konya", "Atlantis", 1)
	open := func(text string) Phrase { return Phrase{Text: text, Verdict: Unclear} }
	for what, c := range map[string]struct {
		first, second answer
		want          Outcome
	}{
		"the phrase was open and is": {written(t, "filtered", all(konya, diamond), p("Konya'daki", "c1"), open("elmas üyelere")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("elmas üyelere")), NeedsDecision},
		"another phrase is open": {written(t, "filtered", all(konya, diamond), p("Konya'daki", "c1"), open("sadık müşterilere")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("sadık müşterilere")), Unusable},
		"the phrase is open, and a real value came in": {written(t, "filtered", all(konya, diamond), p("Konya'daki", "c1"), open("elmas üyelere")),
			written(t, "filtered", all(konya, silver), p("Konya'daki", "c1"), open("elmas üyelere"), p("müşterilere", "c2")), Unusable},
		"a phrase that was there asks for it": {written(t, "filtered", all(konya, diamond), p("Konya'daki elmas üyelere", "c1")),
			written(t, "filtered", all(konya, diamond), p("Konya'daki elmas üyelere", "c1", "c2")), NeedsDecision},
		"one of two values is asked about": {written(t, "filtered", all(atlantis, diamond), p("elmas üyelere")),
			written(t, "filtered", "null", open("elmas üyelere")), Unusable},
		"one phrase asks for two": {written(t, "filtered", all(atlantis, diamond), p("Konya'daki elmas üyelere")),
			written(t, "filtered", all(atlantis, diamond), p("Konya'daki elmas üyelere", "c1", "c2")), NeedsDecision},
	} {
		if result, _, _, err := understand(t, brief, text(t, c.first), text(t, c.second)); err != nil || result.Outcome != c.want {
			t.Errorf("%s: %s, %q, %v; want %s", what, result.Outcome, result.Problems, err, c.want)
		}
	}
}

// An offer that points to everyone is no phrase about the audience, so there is
// room for one.
func TestEveryoneBehindAnOffer(t *testing.T) {
	first := written(t, "everyone", "null", Phrase{Text: "Herkese ücretsiz kargo", Role: RoleOffer, ConditionIDs: []string{EveryoneID}})
	second := written(t, "everyone", "null", p("Herkese", EveryoneID), Phrase{Text: "ücretsiz kargo", Role: RoleOffer})
	if result, _, _, err := understand(t, "Herkese ücretsiz kargo", text(t, first), text(t, second)); err != nil || result.Outcome != Ready {
		t.Errorf("%s, %q, %v; want ready", result.Outcome, result.Problems, err)
	}
}

// A window of two years cannot be written. The phrase may be given up, and may
// not be put onto a condition that says something else.
func TestAPhraseThatIsGivenUpGetsNoOtherCondition(t *testing.T) {
	const brief = "Konya'daki müşterilere, son 2 yılda alışveriş yapanlara"
	years := `{"id":"c3","type":"event","event":"purchase","operator":"happened","within_days":730,"min_count":null,"category":null}`
	first := written(t, "filtered", all(konya, years), p("Konya'daki", "c1"), p("son 2 yılda alışveriş yapanlara", "c3"))
	second := written(t, "filtered", all(konya), p("Konya'daki", "c1"), p("son 2 yılda alışveriş yapanlara", "c1"))
	if result, _, _, err := understand(t, brief, text(t, first), text(t, second)); err != nil || result.Outcome != Unusable {
		t.Errorf("%s, %v; want the correction refused", result.Outcome, err)
	}
}
