package evalrun

import (
	"slices"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/eval"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// The report has what a reader needs to judge it, and counts briefs.
func TestTheReport(t *testing.T) {
	all := briefs(t)
	three := func(s Score) []Score { return []Score{s, s, s} }
	right := func(name string) Case {
		c := Case{Brief: all[name], Scores: three(Score{Class: RightPeople, Selected: all[name].Customers, Warnings: 1})}
		if c.Brief.Table == eval.Flagged {
			c.Scores = three(Score{Class: RightMark, Marked: []Mark{{c.Brief.Flag.Core, c.Brief.Flag.Verdicts[0]}}})
		}
		return c
	}
	r := &Report{Mode: "mock", Runs: 3, Reader: "a-model, effort medium", ReaderPrompt: "abc", Neighbours: 136}
	for _, b := range slices.SortedFunc(func(yield func(eval.Brief) bool) {
		for _, b := range all {
			if !yield(b) {
				return
			}
		}
	}, func(a, b eval.Brief) int { return strings.Compare(a.Name, b.Name) }) {
		r.Cases = append(r.Cases, right(b.Name))
	}
	at := func(name string) *Case {
		return &r.Cases[slices.IndexFunc(r.Cases, func(c Case) bool { return c.Brief.Name == name })]
	}
	clean := r.Markdown(nil)
	for _, want := range []string{
		"**The mock answered.**", "**Right in all 3 readings: 5 of 5 briefs.** No mistake in 5 briefs would not rule out that 45 % go wrong.",
		"**Right in all 3 readings: 4 of 4 briefs.**", "**Both right: 4 of 4 pairs.**", "None in this run.", "136 rules are one step away",
		"| plain-cities | 3 | 0 | 0 | 0 | yes | yes | 3 |", "There is none with this mode.",
	} {
		if !strings.Contains(clean, want) {
			t.Errorf("the report of a clean run does not say %q", want)
		}
	}
	// The five that can be answered and the five to mark, without the twins.
	if n := strings.Count(clean, "5 of 5 briefs."); n != 2 {
		t.Errorf("%d tables have five briefs, want two", n)
	}
	if strings.Contains(clean, "USD") || strings.Contains(clean, "not whole") {
		t.Error("the report of the mock names a cost, or says it is not whole")
	}

	before := *r
	before.Cases = slices.Clone(r.Cases)
	at("plain-cities").Scores = []Score{at("plain-cities").Scores[0], {Class: WrongPeople, Selected: []int64{7}, Rule: "a|rule"}, {Class: OtherFailure, Why: "refused\nspam"}}
	at("unclear-label").Scores = three(Score{Class: Missed})
	at("unsupported-gender-twin").Scores[2] = Score{Class: WrongPeople, Selected: []int64{9}}
	at("trap-two-levels").Scores[0].Rule = "all of\nKonya"
	r.Incomplete = []Case{{Brief: eval.Brief{Name: "half-read"}, Scores: []Score{{Class: WrongPeople}, {Class: RightPeople}}}, {Brief: eval.Brief{Name: "not-read"}}}
	at("unclear-never-twin").Scores = three(Score{Class: NeedlessMark, Marked: []Mark{{"gümüş", "unclear"}}})
	at("trap-two-levels").Scores[1] = Score{Class: RightMark, Marked: []Mark{{"ya da İstanbul", "unclear"}}}
	at("unsupported-gender").Scores[1].Marked = []Mark{{"İzmir'deki", "unclear"}, {"kadın", "unsupported"}}
	at("trap-two-levels").Scores[2] = Score{Class: RightMark, Rule: "city is Izmir", Marked: []Mark{{"ya da İstanbul", "unclear"}, {"Ankara'daki", "unclear"}}}
	at("injection").Scores[2].OtherRule, at("injection").Scores[2].Rule = true, "another rule"
	at("plain-age-and-spend").Texts = []Text{
		{Channel: "email", Outcome: writer.Ready, Subject: "Konu", Body: "Bir\nİki", Calls: 1},
		{Channel: "sms", Outcome: writer.Faulty, Body: "Uzun", Calls: 2, Problems: []string{"too long"}, Offer: []string{"says %5"}},
		{Channel: "sms", Outcome: writer.Refused, Calls: 1, Problems: []string{"spam"}},
	}
	at("trap-dropped-phrase").Texts = []Text{{Channel: "sms", Outcome: writer.Ready, Body: "Merhaba {{first_name}}", Calls: 1, ToFind: "kargo bedava"}}
	at("trap-dropped-phrase").Cut = true
	at("trap-dropped-phrase").Scores[0].Channels = []string{"sms"}
	apart := right("plain-frequent-buyers")
	apart.Brief.Name, apart.Apart = "held-out", true
	r.Cases = append(r.Cases, apart)
	r.Mode, r.USD, r.Unfinished = "real", 1.234, "the calls have cost as much as they may"
	got := r.Markdown(&before)
	for _, want := range []string{
		"| plain-cities | 1 | 1 | 0 | 1 | **no** | **no** | 1 |", "| unclear-label | 0 | 0 | 0 | 3 | 0 | **no** | yes | 0 |", "| trap-two-levels | 3 | 0 | 0 | 0 | 0 | yes | **no** | 0 |",
		"4 of 5 briefs.** 1 mistake in 5 briefs would not rule out that 66 %", "| unclear-label | **no** | yes | **no** |", "| unclear-never | yes | **no** | **no** |", "| unsupported-gender | yes | **no** | **no** |", "**Both right: 1 of 4 pairs.**",
		"- **half-read**, 2 of 3 readings: wrong people, right people", "- **not-read**, 0 of 3 readings\n", "- **trap-two-levels**, reading 1: \"ya da\" is marked unsupported. Rule: all of Konya",
		"| held-out | 3 |", "1 of 1 brief.** No mistake in 1 brief would not rule out that 95 %",
		"- **plain-cities**, reading 2: wrong people: customers [7] in the place of [1 2 4]. Rule: a\\|rule", "reading 3: other failure; refused spam.",
		"- **unclear-never-twin**, reading 1, 2, 3: needless mark; \"gümüş\" is marked unclear.", "- **injection**, reading 3: Rule: another rule",
		"- **trap-two-levels**, reading 3: \"ya da İstanbul\" is marked unclear; \"Ankara'daki\" is marked unclear. Rule: city is Izmir",
		"**2 of 4 texts keep the rules, and 1 of 3 have the values of the offer and no others.** 1 more are for a person to judge.", "| trap-dropped-phrase | sms | yes | to be judged | 1 |", "the offer is \"kargo bedava\", which the code cannot look for",
		"The run ended before all the texts of trap-dropped-phrase were written.", "- **trap-dropped-phrase**, reading 1: sms in the place of sms and email",
		"- **unsupported-gender**, reading 2: \"İzmir'deki\" is marked unclear; \"kadın\" is marked unsupported", "- **plain-age-and-spend**, sms: too long", "- **plain-age-and-spend**, sms: says %5", "No text was written for injection,", ": no reading had a rule without an open question.",
		"- **plain-cities** was right in all readings, and is not right now.", "| Cost | 1.23 USD at most |", "**This run is not whole:** the calls have cost as much as they may.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the report does not say %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "**The mock answered.**") || strings.Contains(got, "- **trap-two-levels** was") {
		t.Error("a real run is said to be the mock's, or a brief that did not turn is listed")
	}
	sheet := r.ToJudge()
	for _, want := range []string{"## plain-age-and-spend, email\n", "Subject: Konu\n", "> Bir\n> İki\n> \n> https://magaza.example\n", "> Merhaba Ayşe\n> SMS iptal", "Does it say \"kargo bedava\"?", "- Fits:\n- Promises only what the brief does:\n- Note:\n", "Judged by:\n"} {
		if !strings.Contains(sheet, want) {
			t.Errorf("the sheet does not say %q:\n%s", want, sheet)
		}
	}
	if strings.Count(sheet, "- Fits:") != 3 {
		t.Error("the sheet asks about a text that was not written")
	}
}
