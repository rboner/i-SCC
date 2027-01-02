package mockclaude

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// found is one phrase the mock knows, where it stands, and what it means.
type found struct {
	from, to   int
	role       string
	verdict    string
	note       string
	conditions []segment.Condition // without an id
	everyone   bool
}

// reading is a brief that the mock reads: what it found so far.
type reading struct {
	brief                string
	all                  []found
	discount, code, ends *string
	channels             []string
}

// meaning says what the match of a pattern is, or that it is nothing.
type meaning func(m []string) (found, bool)

// readBrief writes the answer to a brief as the audience call asks for it.
func readBrief(brief string) string {
	r := reading{brief: brief}
	// A place that a pattern took is not taken again, so the order is the
	// order of preference.
	r.audience()
	r.turnedAround()
	r.offer()
	r.channelsAndTone()
	r.unknown()
	slices.SortFunc(r.all, func(a, b found) int { return a.from - b.from })
	r.askAboutOr()
	return r.answer()
}

// askAboutOr: the mock joins its conditions with "all". One with an "or" in front
// of it, and another group before that, mean more people than the two together,
// so it is asked about. Between them may stand what the mock took for an offer.
func (r *reading) askAboutOr() {
	group := -1 // where the last group ends
	for i, f := range r.all {
		if len(f.conditions) == 0 && !f.everyone {
			continue
		}
		if group >= 0 && orWords.MatchString(r.brief[group:f.from]) {
			r.all[i].conditions, r.all[i].everyone = nil, false
			r.all[i].verdict, r.all[i].note = "unclear", "Mock iki koşulu “ya da” ile birleştiremiyor."
			continue // what goes on behind it, "ya da Bursa'daki 30 yaş üstü", stands behind the same "or"
		}
		group = f.to
	}
}

// add takes every place of a pattern that no earlier pattern took.
func (r *reading) add(pattern *regexp.Regexp, meaning meaning) {
	// What is taken is out of sight, so that a pattern that takes any
	// words begins behind it and not inside it.
	rest := []byte(r.brief)
	for _, f := range r.all {
		for i := f.from; i < f.to; i++ {
			rest[i] = '.'
		}
	}
	for _, at := range pattern.FindAllStringSubmatchIndex(string(rest), -1) {
		m := make([]string, len(at)/2)
		for i := range m {
			if at[2*i] >= 0 {
				m[i] = r.brief[at[2*i]:at[2*i+1]]
			}
		}
		taken := slices.ContainsFunc(r.all, func(f found) bool { return at[0] < f.to && f.from < at[1] })
		if taken || !whole(r.brief, at[0], at[1]) {
			continue
		}
		if f, ok := meaning(m); ok {
			f.from, f.to = at[0], at[1]
			if f.verdict == "" {
				f.verdict = "mapped"
			}
			r.all = append(r.all, f)
		}
	}
}

func (r *reading) audience() {
	r.add(cartWords, func(m []string) (found, bool) {
		if categoryWords.MatchString(m[0]) {
			return found{role: "audience", verdict: "unsupported", note: "Terk edilmiş sepet için kategori seçilemiyor."}, true
		}
		if noCart.MatchString(m[3]) {
			return found{role: "audience", verdict: "unclear", note: "Mock bunu terk edilmiş sepet olarak okuyamıyor."}, true
		}
		return condition(segment.Condition{Type: segment.CartAbandoned, WithinDays: days(m[1], m[2])})
	})
	r.add(purchaseWords, event(segment.Purchase, func(m []string) []string { return m }))
	// The count and the "hiç" can stand on either side of the site.
	r.add(visitWords, event(segment.Visit, func(m []string) []string {
		return []string{m[0], m[1], m[2], m[3] + m[5], m[4] + m[6], m[7]}
	}))
	r.add(cityWords, listed(catalog.City, cityName))
	r.add(tierWords, listed(catalog.LoyaltyTier, tierName))
	r.add(ageUnder, number(segment.Age, segment.AtMost))
	r.add(ageBelow, number(segment.Age, segment.LessThan))
	r.add(ageOver, number(segment.Age, segment.AtLeast))
	r.add(ageAbove, number(segment.Age, segment.MoreThan))
	r.add(spendBetween, spending(segment.MoreThan, segment.LessThan))
	r.add(spendWords, spending(segment.AtLeast))
	r.add(spendAbove, spending(segment.MoreThan))
	r.add(spendBelow, spending(segment.LessThan))
	r.add(everyoneWords, func([]string) (found, bool) { return found{role: "audience", everyone: true}, true })
}

// places returns where a pattern stands, and takes none of it.
func (r *reading) places(pattern *regexp.Regexp) []found {
	known := len(r.all)
	r.add(pattern, func([]string) (found, bool) { return unclear("") })
	out := slices.Clone(r.all[known:])
	r.all = r.all[:known]
	return out
}

// ask makes a question of a phrase about the audience.
func (r *reading) ask(i int, note string) {
	r.all[i].conditions, r.all[i].everyone, r.all[i].verdict, r.all[i].note = nil, false, "unclear", note
}

// turnedAround looks for a "no" that the phrase it belongs to was read without,
// and that makes the opposite of it: "30 yaş üstü hariç", "Bursa'da yaşamayanlara",
// "hariç: gold üyeler", "gold üyelere SMS göndermeyelim". The phrase is a question
// then and no condition, and so is what leads up to it. "Herkese değil" says so
// only when nobody else is named.
func (r *reading) turnedAround() {
	named := slices.ContainsFunc(r.all, func(f found) bool { return len(f.conditions) > 0 })
	for _, n := range r.places(noWords) {
		for i, f := range r.all {
			behind := f.to <= n.from && onlyPeople.MatchString(r.brief[f.to:n.from])
			switch {
			case len(f.conditions) == 0 && !f.everyone:
			case f.everyone && named:
				// "Bütün müşteriler değil, gold üyelere": it does not say who gets it.
				if behind {
					r.all[i].everyone, r.all[i].role = false, "other"
				}
			case behind:
				r.ask(i, "Mock bu olumsuz ifadeyi okuyamıyor.")
				r.all[i].to = n.to
			case n.to <= f.from && label.MatchString(r.brief[n.to:f.from]):
				r.ask(i, "Mock bu olumsuz ifadeyi okuyamıyor.")
				r.all[i].from = n.from
				r.leftOut(r.all[i], true, func(f, next found) (found, found) { return next, f })
			}
		}
	}
	for _, n := range r.places(unsentWords) {
		if sends.MatchString(r.brief[n.from:n.to]) || aboutIt.MatchString(r.brief[n.from:]) {
			continue
		}
		// Of two groups in front of the verb it is about the nearer one.
		nearest := -1
		for i, f := range r.all {
			if f.to <= n.from && samePart.MatchString(r.brief[f.to:n.from]) && (nearest < 0 || f.to > r.all[nearest].to) {
				nearest = i
			}
		}
		if nearest >= 0 {
			r.ask(nearest, "Mock bu olumsuz ifadeyi okuyamıyor.")
			r.all[nearest].to = n.to
		}
	}
	for _, last := range slices.Clone(r.all) {
		if !leavesOut.MatchString(r.brief[last.from:last.to]) {
			continue
		}
		// A comma lists groups only when everybody else is named: "Gold üyeler,
		// Kayseri'dekiler hariç" are the gold ones, and with "herkese" behind it in
		// the same sentence, or anywhere in front, they are left out.
		others := slices.ContainsFunc(r.all, func(f found) bool {
			return f.everyone && (f.to <= last.from || last.to <= f.from && sameSentence.MatchString(r.brief[last.to:f.from]))
		})
		r.leftOut(last, others, func(f, next found) (found, found) { return f, next })
	}
}

// leftOut asks about the phrases that belong to one that says who is left out:
// "Bursa'daki 30 yaş altı gold üyeler hariç". They were read as conditions of their
// own, for these very people. order puts a phrase and the one that was reached
// before it into the order of the brief, which is the other way round behind
// "Hariç:".
func (r *reading) leftOut(reached found, commas bool, order func(f, reached found) (first, second found)) {
	for {
		i := slices.IndexFunc(r.all, func(f found) bool {
			first, second := order(f, reached)
			return len(f.conditions) > 0 && first.to <= second.from && r.leadsTo(first, second, commas)
		})
		if i < 0 {
			return
		}
		reached = r.all[i]
		r.ask(i, "Mock bu “hariç”in neyi kapsadığını bilemiyor.")
	}
}

// leadsTo says whether a phrase goes on with the one behind it. commas says that a
// comma between them makes a list.
func (r *reading) leadsTo(f, next found, commas bool) bool {
	switch between := r.brief[f.to:next.from]; strings.TrimSpace(between) {
	case ",":
		return commas
	case "":
		return !toWhom.MatchString(r.brief[f.from:f.to])
	default:
		return joins.MatchString(between)
	}
}

func condition(c segment.Condition) (found, bool) {
	return found{role: "audience", conditions: []segment.Condition{c}}, true
}

// unclear is a phrase about the audience that a person has to decide about.
func unclear(note string) (found, bool) {
	return found{role: "audience", verdict: "unclear", note: note}, true
}

// event is something a customer did. order puts the parts of a match in one
// order: the window and its unit, the count, the "hiç", and the end of the verb.
func event(kind string, order func(m []string) []string) meaning {
	return func(m []string) (found, bool) {
		m = order(m)
		c := segment.Condition{Type: segment.Event, Event: kind, Operator: segment.Happened, WithinDays: days(m[1], m[2]), MinCount: count(m[3])}
		switch {
		case negated.MatchString(m[5]) && c.MinCount != nil:
			// Who did not buy three times may have bought twice.
			return unclear("“En az N kez” olumsuz bir fiille koşul olamıyor.")
		case negated.MatchString(m[5]):
			c.Operator = segment.NotHappened
		case !happened.MatchString(m[5]):
			return unclear("Mock bu fiili tanımıyor.") // "yapmadıysanız", "yapmadılar"
		}
		if m[4] != "" && c.WithinDays == nil {
			return unclear("“Hiç” için bir süre gerekiyor.")
		}
		return condition(c)
	}
}

// listed is one or more names of a field, or everybody but them.
func listed(field string, name *regexp.Regexp) meaning {
	return func(m []string) (found, bool) {
		c := segment.Condition{Type: segment.Attribute, Field: field, Operator: segment.In}
		if excludes.MatchString(m[0]) {
			c.Operator = segment.NotIn
		}
		if notThem.MatchString(m[0]) && excepts.MatchString(m[0]) {
			return unclear("Mock iki olumsuz ifadeyi birlikte okuyamıyor.") // "gold olmayanlar hariç" are the gold ones
		}
		for _, n := range name.FindAllString(m[0], -1) {
			if value, ok := catalog.Resolve(field, n); ok && !slices.Contains(c.Values, value) {
				c.Values = append(c.Values, value)
			}
		}
		return condition(c)
	}
}

// number is a bound, or two of them, each with its number as the brief has it.
// "Olmayan" behind it turns it around, and an amount with kuruş is no whole
// number: the mock knows neither, and asks.
func number(field string, operators ...string) meaning {
	return func(m []string) (found, bool) {
		if notThem.MatchString(m[0]) {
			return found{}, false
		}
		f := found{role: "audience"}
		for i, operator := range operators {
			n, err := strconv.ParseInt(strings.ReplaceAll(m[i+1], ".", ""), 10, 64)
			if err != nil {
				return found{}, false
			}
			f.conditions = append(f.conditions, segment.Condition{Type: segment.Number, Field: field, Operator: operator, Value: &n})
		}
		return f, true
	}
}

// spending is a bound on what a customer spent. A verb that does not say that
// they did may say the opposite: "harcamayan".
func spending(operators ...string) meaning {
	bound := number(segment.LifetimeSpend, operators...)
	return func(m []string) (found, bool) {
		if !spent.MatchString(m[len(m)-1]) {
			return unclear("Mock bu fiili tanımıyor.")
		}
		return bound(m)
	}
}

// offer keeps the first of each part of the offer.
func (r *reading) offer() {
	keep := func(to **string, value string) (found, bool) {
		if *to == nil {
			*to = &value
		}
		return found{role: "offer"}, true
	}
	r.add(codeWords, func(m []string) (found, bool) { return keep(&r.code, m[1]) })
	r.add(endWords, func(m []string) (found, bool) { return keep(&r.ends, m[1]) })
	r.add(offerWords, func(m []string) (found, bool) { return keep(&r.discount, m[1]) })
}

func (r *reading) channelsAndTone() {
	r.add(channelWords, func(m []string) (found, bool) {
		channel := "email"
		if strings.EqualFold(m[1], "sms") {
			channel = "sms"
		}
		if !slices.Contains(r.channels, channel) {
			r.channels = append(r.channels, channel)
		}
		return found{role: "channel"}, true
	})
	if len(r.channels) == 0 {
		r.channels = []string{"sms", "email"}
	}
	r.add(toneWords, func([]string) (found, bool) { return found{role: "tone"}, true })
	r.add(signalWords, func([]string) (found, bool) { return found{role: "tone"}, true })
}

// unknown is for what is left: whoever it is, the mock does not know them.
func (r *reading) unknown() {
	r.add(peopleWords, func(m []string) (found, bool) {
		// "Değerli müşterilerimize" is about nobody else.
		return somebody, slices.ContainsFunc(strings.Fields(fold(m[0])), func(w string) bool { return !little.MatchString(w) && !folk.MatchString(w) })
	})
	r.add(doingWords, func([]string) (found, bool) { return somebody, true })
	r.add(fromThereWords, func([]string) (found, bool) { return somebody, true })
	r.add(exceptWords, func(m []string) (found, bool) { return somebody, !goods.MatchString(m[0]) })
	r.beside()
}

// somebody is a phrase about people that the mock does not know.
var somebody = found{role: "audience", verdict: "unsupported", note: "Mock bu ifadeyi tanımıyor."}

// phrase is a phrase as the schema of the audience call has it.
type phrase struct {
	Text         string   `json:"source_phrase"`
	Role         string   `json:"role"`
	Note         string   `json:"note"`
	ConditionIDs []string `json:"condition_ids"`
	Verdict      string   `json:"verdict"`
}

// answer writes down what was found.
func (r *reading) answer() string {
	phrases, conditions, everyone := []phrase{}, []map[string]any{}, false
	filtered := slices.ContainsFunc(r.all, func(f found) bool { return len(f.conditions) > 0 })
	for _, f := range r.all {
		p := phrase{Text: r.brief[f.from:f.to], Role: f.role, Note: f.note, ConditionIDs: []string{}, Verdict: f.verdict}
		for _, c := range f.conditions {
			c.ID = fmt.Sprintf("c%d", len(conditions)+1)
			p.ConditionIDs = append(p.ConditionIDs, c.ID)
			conditions = append(conditions, written(c))
		}
		if f.everyone {
			// "Bütün müşterilere" next to a condition only says "to them".
			if filtered || everyone {
				p.Role = "other"
			} else {
				p.ConditionIDs, everyone = []string{"everyone"}, true
			}
		}
		phrases = append(phrases, p)
	}
	answer := map[string]any{
		"criteria": phrases, "scope": "filtered", "rule": nil, "channels": r.channels,
		"offer": map[string]*string{"discount": r.discount, "code": r.code, "ends": r.ends},
	}
	if everyone {
		answer["scope"] = "everyone"
	}
	if len(conditions) > 0 {
		answer["rule"] = map[string]any{"match": "all", "conditions": conditions}
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		panic(err) // maps of strings and numbers always encode
	}
	return string(encoded)
}

// whole says whether a stretch begins and ends where a word does: "altın" is
// a tier, and in "altında" it is none.
func whole(s string, from, to int) bool {
	before, _ := utf8.DecodeLastRuneInString(s[:from])
	after, _ := utf8.DecodeRuneInString(s[to:])
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	return !letter(before) && !letter(after)
}

// written gives a condition the fields that the schema asks of its type,
// and no other.
func written(c segment.Condition) map[string]any {
	out := map[string]any{"id": c.ID, "type": c.Type}
	switch c.Type {
	case segment.Attribute:
		out["field"], out["operator"], out["values"] = c.Field, c.Operator, c.Values
	case segment.Number:
		out["field"], out["operator"], out["value"] = c.Field, c.Operator, c.Value
	case segment.Event:
		out["event"], out["operator"], out["within_days"], out["min_count"], out["category"] = c.Event, c.Operator, c.WithinDays, c.MinCount, nil
	case segment.CartAbandoned:
		out["within_days"] = c.WithinDays
	}
	return out
}

func days(n, unit string) *int {
	value := count(n)
	if value == nil {
		return nil
	}
	all := *value * map[byte]int{'g': 1, 'h': 7, 'a': 30}[fold(unit)[0]]
	return &all
}

func count(n string) *int {
	value, err := strconv.Atoi(n)
	if err != nil {
		return nil
	}
	return &value
}
