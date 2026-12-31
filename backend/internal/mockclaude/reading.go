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
	r.offer()
	r.channelsAndTone()
	r.unknown()
	slices.SortFunc(r.all, func(a, b found) int { return a.from - b.from })
	r.askAboutOr()
	return r.answer()
}

// askAboutOr: the mock joins its conditions with "all". Two of them with an
// "or" between them mean more people than that, so the second one is asked
// about.
func (r *reading) askAboutOr() {
	has := make([]bool, len(r.all))
	for i, f := range r.all {
		has[i] = len(f.conditions) > 0
	}
	for i := 1; i < len(r.all); i++ {
		if has[i-1] && has[i] && orWords.MatchString(r.brief[r.all[i-1].to:r.all[i].from]) {
			r.all[i].conditions, r.all[i].verdict, r.all[i].note = nil, "unclear", "Mock iki koşulu “ya da” ile birleştiremiyor."
		}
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
	r.add(spendBetween, number(segment.LifetimeSpend, segment.MoreThan, segment.LessThan))
	r.add(spendWords, number(segment.LifetimeSpend, segment.AtLeast))
	r.add(spendAbove, number(segment.LifetimeSpend, segment.MoreThan))
	r.add(spendBelow, number(segment.LifetimeSpend, segment.LessThan))
	r.add(everyoneWords, func([]string) (found, bool) { return found{role: "audience", everyone: true}, true })
}

func condition(c segment.Condition) (found, bool) {
	return found{role: "audience", conditions: []segment.Condition{c}}, true
}

// event is something a customer did. order puts the parts of a match in one
// order: the window and its unit, the count, the "hiç", and the end of the verb.
func event(kind string, order func(m []string) []string) meaning {
	return func(m []string) (found, bool) {
		m = order(m)
		c := segment.Condition{Type: segment.Event, Event: kind, Operator: segment.Happened, WithinDays: days(m[1], m[2]), MinCount: count(m[3])}
		switch {
		case negated.MatchString(m[5]):
			c.Operator, c.MinCount = segment.NotHappened, nil
		case !happened.MatchString(m[5]):
			// "alışveriş yapmaya", "alışveriş yapmadığını"
			return found{role: "audience", verdict: "unclear", note: "Mock bu fiili tanımıyor."}, true
		}
		if m[4] != "" && c.WithinDays == nil {
			return found{role: "audience", verdict: "unclear", note: "“Hiç” için bir süre gerekiyor."}, true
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
		return somebody, saysWho(m[0])
	})
	r.add(doingWords, func([]string) (found, bool) { return somebody, true })
	r.add(fromThereWords, func([]string) (found, bool) { return somebody, true })
	r.beside()
}

// somebody is a phrase about people that the mock does not know.
var somebody = found{role: "audience", verdict: "unsupported", note: "Mock bu ifadeyi tanımıyor."}

// saysWho says whether some words have more in them than small ones.
func saysWho(words string) bool {
	return slices.ContainsFunc(strings.Fields(words), func(w string) bool { return !small.MatchString(w) })
}

// beside is for the words right next to a phrase about the audience. Turkish
// puts what narrows a group in front of it: "Samsun'daki" before "gold üyelere"
// says who is meant, and so does "öğrencilere" behind "Bursa'daki". Without
// them the rule would be for everybody around them. Also next to a phrase that
// is asked about: when that one is dropped, the other is still there.
func (r *reading) beside() {
	known := slices.Clone(r.all)
	slices.SortFunc(known, func(a, b found) int { return a.from - b.from })
	for i, f := range known {
		if f.role != "audience" {
			continue
		}
		from, to := 0, len(r.brief)
		if i > 0 {
			from = known[i-1].to
		}
		if i+1 < len(known) {
			to = known[i+1].from
		}
		front, text, behind := r.brief[from:f.from], r.brief[f.from:f.to], r.brief[f.to:to]

		r.takeBeside(placeInFront, front, from)
		r.takeBeside(townInFront, front, from)
		r.takeBeside(joinedInFront, front, from)
		if severalNames.MatchString(text) {
			r.takeBeside(listedInFront, front, from)
		}
		if f.everyone || closed.MatchString(text) {
			continue
		}
		r.takeBehind(wordsBehind.FindString(behind), f.to, i+1 < len(known) && known[i+1].role == "audience")
	}
}

// takeBehind takes the people that a phrase waits for: up to the first word in
// the plural, "üniversiteli öğrencilerimize", or one word, "esnafa". Between
// two groups it takes all, "kadın" in "Bursa'daki kadın gold üyelere".
func (r *reading) takeBehind(stretch string, from int, between bool) {
	words := strings.Fields(stretch)
	first := slices.IndexFunc(words, saysWho)
	if first < 0 {
		return
	}
	words = words[first:]
	for !saysWho(words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	if !between {
		last := slices.IndexFunc(words[:min(3, len(words))], inPlural.MatchString)
		words = words[:max(last, 0)+1]
	}
	who := strings.Join(words, " ")
	r.takeWords(from+strings.Index(stretch, " "+who)+1, len(who))
}

// takeBeside takes what the first group of a pattern matches in a stretch of
// the brief that begins at from.
func (r *reading) takeBeside(pattern *regexp.Regexp, stretch string, from int) {
	at := pattern.FindStringSubmatchIndex(stretch)
	if at == nil {
		return
	}
	r.takeWords(from+at[2], at[3]-at[2])
}

// takeWords takes a stretch as somebody the mock does not know, unless a part
// of it is taken.
func (r *reading) takeWords(from, length int) {
	f := somebody
	f.from, f.to = from, from+length
	if !slices.ContainsFunc(r.all, func(o found) bool { return f.from < o.to && o.from < f.to }) {
		r.all = append(r.all, f)
	}
}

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
	all := *value * map[string]int{"gün": 1, "hafta": 7, "ay": 30}[strings.ToLower(unit)]
	return &all
}

func count(n string) *int {
	value, err := strconv.Atoi(n)
	if err != nil {
		return nil
	}
	return &value
}
