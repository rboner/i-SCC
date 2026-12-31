package audience

import "testing"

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
		"two misquoted, and one is mapped": {"Konya'daki sadk müşterilere ve esk müşterilere",
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("sadık müşterilere"), open("eski müşterilere")),
			written(t, "filtered", all(konya), p("Konya'daki", "c1"), open("sadk müşterilere"), p("esk müşterilere", "c1")), Unusable},
	} {
		if result, _, _, err := understand(t, c.brief, text(t, c.first), text(t, c.second)); err != nil || result.Outcome != c.want {
			t.Errorf("%s: %s, %q, %v; want %s", what, result.Outcome, result.Problems, err, c.want)
		}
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

func TestALetterThatNoEndingChanged(t *testing.T) {
	if !beginsIn("hediye kabı verelim", "hediye kap") || beginsIn("hediye kablo verelim", "hediye kap") {
		t.Error("\"kap\" stands in \"kabı\", and not in \"kablo\"")
	}
}
