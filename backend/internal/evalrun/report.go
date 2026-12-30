package evalrun

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/rboner/i-SCC/backend/internal/content"
	"github.com/rboner/i-SCC/backend/internal/eval"
	"github.com/rboner/i-SCC/backend/internal/writer"
)

// Markdown writes a report for a person. before is the run before it with
// the same mode, or nil.
//
// Everything is a number of briefs out of a number of briefs, never a
// percentage of readings: three readings of one brief are not three briefs.
func (r *Report) Markdown(before *Report) string {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	r.head(p)
	answerable := r.of(func(c Case) bool { return !c.Apart && c.Brief.Table == eval.Answerable && c.Brief.Kind != eval.Twin })
	flagged := r.of(func(c Case) bool { return !c.Apart && c.Brief.Table == eval.Flagged })
	twins := r.of(func(c Case) bool { return !c.Apart && c.Brief.Kind == eval.Twin })
	apart := r.of(func(c Case) bool { return c.Apart })

	p("## The ten briefs\n")
	p("The briefs and the prompt come from the same hands. The briefs are cases that were chosen, and no sample of what marketers write.\n")
	p("### Briefs whose audience can be written as a rule\n")
	r.answerable(p, answerable)
	p("### Briefs with a part that has to be marked\n")
	r.flagged(p, flagged)
	r.twins(p, twins, flagged)
	r.keptApart(p, apart)
	r.toRead(p)
	r.texts(p)
	r.turned(p, before)

	p("## What the customers of the cases can tell apart\n")
	p("%d rules are one step away from a rule written by hand. %d of them mean the same, by the note in their case, and every other one selects other customers. A mistake that is more than one step away may go unseen.", r.Neighbours, r.Same)
	return b.String()
}

// head says what was run, and how whole it is.
func (r *Report) head(p printer) {
	p("# Eval of %s, %s\n", r.StartedAt.Format("2006-01-02 15:04"), r.Mode)
	if r.Mode != "real" {
		p("**The mock answered.** It knows the few words that it was given. This run shows that the measuring works, and says nothing about Claude.\n")
	}
	if r.Unfinished != "" {
		p("**This run is not whole:** %s. What follows are the briefs that were read %d times until then.\n", r.Unfinished, r.Runs)
	}
	if len(r.Incomplete) > 0 {
		p("These briefs were not read as often, and are in no table and no sum:\n")
		for _, c := range r.Incomplete {
			p("- **%s**, %d of %d readings%s", c.Brief.Name, len(c.Scores), r.Runs, classesOf(c.Scores))
		}
		p("")
	}
	p("| | |\n| :- | :- |")
	p("| Reads the briefs | %s, prompt `%s` |", r.Reader, r.ReaderPrompt)
	p("| Writes the texts | %s, prompt `%s` |", r.Writer, r.WriterPrompt)
	p("| Readings of each brief | %d, past the stored answers |", r.Runs)
	p("| Calls | %d; %d tokens in, %d of them from the cache; %d out |", r.Calls, r.InputTokens, r.CachedTokens, r.OutputTokens)
	if r.Mode == "real" {
		p("| Cost | %.2f USD at most |", r.USD)
	}
	p("| Time | %s |\n", r.EndedAt.Sub(r.StartedAt).Round(1e9))
}

// twins puts each twin next to its brief.
func (r *Report) twins(p printer, twins, flagged []Case) {
	p("## The twins\n")
	p("A twin is one of the marked briefs with only those words replaced by words that can be used. The brief has to be marked, and its twin has to select the right people without a mark, each in all %d readings: this is what measures needless marks. The twins are not among the ten.\n", r.Runs)
	r.answerable(p, twins)
	p("| Pair | The brief is marked | Its twin is right | Both |\n| :- | :-: | :-: | :-: |")
	pairs, both := 0, 0
	for _, twin := range twins {
		at := slices.IndexFunc(flagged, func(c Case) bool { return c.Brief.Name == twin.Brief.TwinOf })
		if at < 0 {
			continue
		}
		marked := flagged[at].AllRight()
		clean := twin.AllRight()
		pairs++
		if marked && clean {
			both++
		}
		p("| %s | %s | %s | %s |", twin.Brief.TwinOf, yes(marked), yes(clean), yes(marked && clean))
	}
	p("\n**Both right: %d of %d pairs.**\n", both, pairs)
}

func (r *Report) keptApart(p printer, apart []Case) {
	p("## Briefs that were kept out of the repository\n")
	if len(apart) == 0 {
		p("None in this run. They are measured once the prompt is frozen.\n")
	} else {
		p("They came from a folder outside of it. Whether nobody who worked on the prompt had read them is for their author to say.\n")
		r.answerable(p, slices.DeleteFunc(slices.Clone(apart), func(c Case) bool { return c.Brief.Table != eval.Answerable }))
		r.flagged(p, slices.DeleteFunc(slices.Clone(apart), func(c Case) bool { return c.Brief.Table != eval.Flagged }))
	}
}

func (r *Report) of(which func(Case) bool) []Case {
	return slices.DeleteFunc(slices.Clone(r.Cases), func(c Case) bool { return !which(c) })
}

type printer func(format string, args ...any)

func (r *Report) answerable(p printer, cases []Case) {
	r.table(p, cases, "Right people | Wrong people | Needless mark", RightPeople, WrongPeople, NeedlessMark)
}

func (r *Report) flagged(p printer, cases []Case) {
	r.table(p, cases, "Right words marked | With the other verdict | Only other words | Missed", RightMark, WrongVerdict, WrongMark, Missed)
}

// table has a row for each brief: how many of its readings came to what.
func (r *Report) table(p printer, cases []Case, columns string, classes ...Class) {
	if len(cases) == 0 {
		return
	}
	p("| Brief | %s | Other failure | Right in all %d | Same in all %d | Warnings |\n| :- |%s :-: | :-: | -: |", columns, r.Runs, r.Runs, strings.Repeat(" -: |", len(classes)+1))
	right := 0
	for _, c := range cases {
		row, warnings := []string{c.Brief.Name}, 0
		for _, class := range append(classes, OtherFailure) {
			n := 0
			for _, s := range c.Scores {
				if s.Class == class {
					n++
				}
			}
			row = append(row, fmt.Sprint(n))
		}
		for _, s := range c.Scores {
			warnings += s.Warnings
		}
		if c.AllRight() {
			right++
		}
		p("| %s | %s | %s | %d |", strings.Join(row, " | "), yes(c.AllRight()), yes(c.AllSame()), warnings)
	}
	mistakes := "No mistake"
	if wrong := len(cases) - right; wrong == 1 {
		mistakes = "1 mistake"
	} else if wrong > 1 {
		mistakes = fmt.Sprintf("%d mistakes", wrong)
	}
	p("\n**Right in all %d readings: %d of %s.** %s in %s would not rule out that %d %% go wrong.\n", r.Runs, right, briefsOf(len(cases)), mistakes, briefsOf(len(cases)), bound(len(cases), len(cases)-right))
}

// bound is the rate of mistakes, in percent, that n cases with so many of
// them wrong do not rule out: with a higher one, so few mistakes would come
// up less than once in twenty times.
func bound(n, wrong int) int {
	if wrong >= n {
		return 100
	}
	// The chance of at most so many mistakes falls as the rate grows.
	chance := func(rate float64) float64 {
		sum, term := 0.0, math.Pow(1-rate, float64(n))
		for i := 0; i <= wrong; i++ {
			sum += term
			term *= float64(n-i) / float64(i+1) * rate / (1 - rate)
		}
		return sum
	}
	low, high := 0.0, 1.0
	for range 40 {
		if middle := (low + high) / 2; chance(middle) > 0.05 {
			low = middle
		} else {
			high = middle
		}
	}
	return int(math.Round(100 * low))
}

// classesOf says what the readings of a brief came to that has not all of them.
func classesOf(scores []Score) string {
	if len(scores) == 0 {
		return ""
	}
	classes := make([]string, len(scores))
	for i, s := range scores {
		classes[i] = strings.ReplaceAll(string(s.Class), "_", " ")
	}
	return ": " + strings.Join(classes, ", ")
}

func briefsOf(n int) string {
	if n == 1 {
		return "1 brief"
	}
	return fmt.Sprintf("%d briefs", n)
}

func yes(b bool) string {
	if b {
		return "yes"
	}
	return "**no**"
}

// toRead lists what a person has to look at: every reading that was not
// right, and the right people found by a rule that nobody expected.
func (r *Report) toRead(p printer) {
	var wrong, other, channels, more, left []found
	for _, c := range r.Cases {
		for i, s := range c.Scores {
			rule := ""
			if s.Rule != "" {
				rule = " Rule: " + oneLine(s.Rule)
			}
			if !s.Class.Right() {
				what := strings.ReplaceAll(string(s.Class), "_", " ")
				if s.Class == WrongPeople {
					what += fmt.Sprintf(": customers %v in the place of %v", s.Selected, c.Brief.Customers)
				}
				for _, m := range s.Marked {
					what += fmt.Sprintf("; %q is marked %s", oneLine(m.Text), m.Verdict)
				}
				if s.Why != "" {
					what += "; " + oneLine(s.Why)
				}
				wrong = add(wrong, c.Brief.Name, i+1, what+"."+rule)
			}
			if s.Class == RightMark && len(s.Marked) > 1 {
				what := []string{}
				for _, m := range s.Marked {
					what = append(what, fmt.Sprintf("%q as %s", oneLine(m.Text), m.Verdict))
				}
				more = add(more, c.Brief.Name, i+1, strings.Join(what, ", "))
			}
			if s.Class == RightMark && s.Rule != "" {
				left = add(left, c.Brief.Name, i+1, strings.TrimSpace(rule))
			}
			if s.Channels != nil {
				channels = add(channels, c.Brief.Name, i+1, fmt.Sprintf("%s in the place of %s", strings.Join(s.Channels, " and "), strings.Join(c.Brief.Channels, " and ")))
			}
			if s.OtherRule {
				other = add(other, c.Brief.Name, i+1, strings.TrimSpace(rule))
			}
		}
	}
	p("## Readings that were not right\n")
	list(p, lines(wrong))
	p("## Right marks with others next to them\n")
	p("The words that had to be marked are, and more than those. It counts as right: the campaign stops at the right place, and somebody is asked more than they had to be.\n")
	list(p, lines(more))
	p("## The rule next to a right mark\n")
	p("A brief to mark counts as right by its mark alone. What the rest of it became is not scored, and is here for somebody to read.\n")
	list(p, lines(left))
	p("## Readings with other channels\n")
	p("The brief names its channels, or none and then both are meant. A reading with others is not counted as wrong: the tables are about the people.\n")
	list(p, lines(channels))
	p("## Same people, another rule\n")
	p("The rule selects the customers that are expected and is not the one written by hand. Somebody has to read whether it means the same.\n")
	list(p, lines(other))
}

// found is something to read about one brief, with the readings it is true
// for: three readings that came to the same are one line.
type found struct {
	brief, what string
	readings    []string
}

func add(all []found, brief string, reading int, what string) []found {
	for i := range all {
		if all[i].brief == brief && all[i].what == what {
			all[i].readings = append(all[i].readings, fmt.Sprint(reading))
			return all
		}
	}
	return append(all, found{brief, what, []string{fmt.Sprint(reading)}})
}

func lines(all []found) []string {
	out := make([]string, len(all))
	for i, f := range all {
		out[i] = fmt.Sprintf("- **%s**, reading %s: %s", f.brief, strings.Join(f.readings, ", "), f.what)
	}
	return out
}

func list(p printer, lines []string) {
	if len(lines) == 0 {
		lines = []string{"None."}
	}
	p("%s\n", strings.Join(lines, "\n"))
}

// texts reports what the code can see in the texts.
func (r *Report) texts(p printer) {
	p("## The texts\n")
	p("One text for each channel of a brief that can be answered, for its first reading that leaves nothing open. The code looks at the length for every name, the variable, links and HTML, and looks for the percentages, amounts, codes and days of the offer that is written down in the case, for others that it does not have, and for a few words of a promise such as \"ücretsiz\". It cannot see a promise in other words, or one that says the opposite: \"İndirim sona erdi, kod geçmez\" passes. Tone, meaning, Turkish and every promise are for a person to judge, in `texts.md`.\n")
	p("| Brief | Channel | Keeps the rules | Has the values of the offer and no others | Calls |\n| :- | :- | :-: | :-: | -: |")
	written, keeps, says, unseen := 0, 0, 0, 0
	var notes, without, cut []string
	for _, c := range r.Cases {
		if c.Brief.Table != eval.Answerable {
			continue
		}
		switch {
		case c.Cut:
			cut = append(cut, c.Brief.Name)
		case len(c.Texts) == 0:
			without = append(without, c.Brief.Name)
		}
		for _, t := range c.Texts {
			written++
			inOrder, same := t.Outcome == writer.Ready, t.Body != "" && len(t.Offer) == 0
			if inOrder {
				keeps++
			}
			offer := yes(same)
			switch {
			case same && t.ToFind != "":
				unseen++
				offer = "to be judged"
				notes = append(notes, fmt.Sprintf("- **%s**, %s: the offer is %q, which the code cannot look for", c.Brief.Name, t.Channel, oneLine(t.ToFind)))
			case same:
				says++
			}
			p("| %s | %s | %s | %s | %d |", c.Brief.Name, t.Channel, yes(inOrder), offer, t.Calls)
			for _, note := range slices.Concat(t.Problems, t.Offer) {
				notes = append(notes, fmt.Sprintf("- **%s**, %s: %s", c.Brief.Name, t.Channel, oneLine(note)))
			}
		}
	}
	p("\n**%d of %d texts keep the rules, and %d of %d have the values of the offer and no others.** %d more are for a person to judge.\n", keeps, written, says, written-unseen, unseen)
	if len(notes) > 0 {
		list(p, notes)
	}
	if len(without) > 0 {
		p("No text was written for %s: no reading was without an open question.\n", strings.Join(without, ", "))
	}
	if len(cut) > 0 {
		p("The run ended before all the texts of %s were written.\n", strings.Join(cut, ", "))
	}
}

// turned lists the briefs that went from right to not right, or back, since
// the run before. The sums of two runs are not compared: with so few briefs
// one more or less says nothing, and which one it is does.
func (r *Report) turned(p printer, before *Report) {
	p("## Since the run before\n")
	if before == nil {
		p("There is none with this mode.\n")
		return
	}
	was := map[string]bool{}
	for _, c := range before.Cases {
		was[c.Brief.Name] = c.AllRight()
	}
	var lines []string
	for _, c := range r.Cases {
		if old, known := was[c.Brief.Name]; known && old != c.AllRight() {
			lines = append(lines, fmt.Sprintf("- **%s** was %s in all readings, and is %s now.", c.Brief.Name, right(old), right(c.AllRight())))
		}
	}
	p("Compared with %s, %s, prompts `%s` and `%s`.\n", before.StartedAt.Format("2006-01-02 15:04"), before.Reader, before.ReaderPrompt, before.WriterPrompt)
	list(p, lines)
}

func right(b bool) string {
	if b {
		return "right"
	}
	return "not right"
}

// ToJudge is the sheet that a person fills in: every text as a customer named
// Ayşe would get it, with what the system adds, and room for a verdict. No model judges the words of a model here.
func (r *Report) ToJudge() string {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	p("# The texts of %s, %s, to be judged by a person\n", r.StartedAt.Format("2006-01-02 15:04"), r.Mode)
	p("For each text: does it fit, in tone, in meaning and in its Turkish? And does it promise anything that the brief does not, or take the offer back? Write `yes` or `no` and one sentence why.\n")
	p("Judged by:\n")
	for _, c := range r.Cases {
		for _, t := range c.Texts {
			if t.Body == "" {
				continue
			}
			p("## %s, %s\n", c.Brief.Name, t.Channel)
			p("Brief: %s\n", oneLine(c.Brief.Brief))
			if t.ToFind != "" {
				p("Does it say %q?\n", oneLine(t.ToFind))
			}
			subject, body := content.Render(content.Text{Channel: t.Channel, Subject: t.Subject, Body: t.Body}, "Ayşe")
			if subject != "" {
				p("Subject: %s\n", oneLine(subject))
			}
			p("%s\n", "> "+strings.ReplaceAll(body, "\n", "\n> "))
			p("- Fits:\n- Promises only what the brief does:\n- Note:\n")
		}
	}
	return b.String()
}

// oneLine keeps words of a model from breaking a table or a list.
func oneLine(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "|", "\\|")
}
