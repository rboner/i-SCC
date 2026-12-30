package mockclaude

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// Marketing answers the calls of this project with a small vocabulary. It
// finds the words below in a brief and reports what it does not know about
// the audience as unsupported. It understands nothing: "X'dekiler hariç" is
// a pattern, and a brief that says the same in other words is not read.
//
// It is there so that the whole way from a brief to a sent message can be
// walked without a key. What it answers says nothing about Claude.
func Marketing(r Request) Reply {
	if properties, _ := r.Schema["properties"].(map[string]any); properties["body"] != nil {
		if reply, told := signal(r.User); told {
			return reply
		}
		return writeText(r)
	}
	brief := between(r.User, "<brief>\n", "\n</brief>")
	if reply, told := signal(brief); told {
		return reply
	}
	return Reply{Text: readBrief(brief)}
}

// writeText writes a text out of the offer it is given and nothing else.
// "mock:uzun" makes it too long at first, and "mock:hepuzun" also when it is
// asked to correct that. The pieces come slowly enough to be seen.
func writeText(r Request) Reply {
	value := func(name string) string {
		return between(between(r.User, "<offer>\n", "\n</offer>")+"\n", name+": ", "\n")
	}
	body := "Merhaba {{first_name}}, sizi mağazamıza bekliyoruz."
	if discount := value("indirim"); discount != "" {
		body = "Merhaba {{first_name}}, sizin için " + discount + " var."
	}
	if code := value("kod"); code != "" {
		body += " Kodunuz: " + code + "."
	}
	if ends := value("son gün"); ends != "" {
		body += " Son gün " + ends + "."
	}
	_, corrects := strings.CutPrefix(r.User[strings.LastIndex(r.User, "\n\n")+1:], "\nWrite it again")
	long := strings.Contains(r.User, "mock:hepuzun") || strings.Contains(r.User, "mock:uzun") && !corrects
	if long {
		body += strings.Repeat(" Bu fırsatı kaçırmayın.", 8)
	}
	answer := map[string]string{"body": body}
	if properties, _ := r.Schema["properties"].(map[string]any); properties["subject"] != nil {
		answer["subject"] = "Size özel bir haberimiz var"
		if long {
			answer["subject"] += strings.Repeat(", kaçırmayın", 6)
		}
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		panic(err) // a map of strings always encodes
	}
	return Reply{Text: string(encoded), Pause: 20 * time.Millisecond}
}

// The words that make the mock fail in one of the ways the real API can.
// They are written into the brief.
var signals = map[string]Reply{
	"mock:ret":     {StopReason: "refusal", Refused: "general_harms"},
	"mock:kesik":   {StopReason: "max_tokens", Text: `{"criteria":[{"source_phrase":"`},
	"mock:sema":    {StopReason: "schema_enforcement_failed"},
	"mock:mesgul":  {Status: 529},
	"mock:anahtar": {Status: 401},
	"mock:kopuk":   {Text: `{"criteria":[],"scope":"filtered","rule":null}`, CutAfter: 1},
}

func signal(brief string) (Reply, bool) {
	for word, reply := range signals {
		if strings.Contains(brief, word) {
			return reply, true
		}
	}
	return Reply{}, false
}

func between(s, from, to string) string {
	_, s, _ = strings.Cut(s, from)
	s, _, _ = strings.Cut(s, to)
	return s
}

// found is one phrase the mock knows, where it stands, and what it means.
type found struct {
	from, to   int
	role       string
	verdict    string
	note       string
	conditions []segment.Condition // without an id
	everyone   bool
}

const (
	window = `(?:son (\d+) (gün|hafta|ay)\p{L}* )?`
	times  = `(?:en az (\d+) kez )?`
	who    = `(?: (?:müşteri|üye|kullanıcı)\p{L}*)?`
	manner = `(?:samimi|resmi|nazik|eğlenceli|kısa)`
)

var (
	cartWords     = regexp.MustCompile(`(?i)` + window + `sepet\p{L}*((?: \p{L}+){0,3}?) (?:almayan|(?:alışveriş|satın alma|ödeme) yapmayan|bırakan|unutan|tamamlamayan)\p{L}*` + who)
	purchaseWords = regexp.MustCompile(`(?i)` + window + times + `(hiç )?(?:alışveriş yap|satın alma yap|satın al)(\p{L}+)` + who)
	visitWords    = regexp.MustCompile(`(?i)` + window + times + `(hiç )?site\p{L}* ` + times + `(hiç )?(?:ziyaret e[dt]|gir)(\p{L}+)` + who)
	ageOver       = regexp.MustCompile(`(?i)(\d+) yaş(?:ın)?(?: ve)? (?:üstü|üzeri)\p{L}*` + who)
	ageBelow      = regexp.MustCompile(`(?i)(\d+) yaş(?:ın)? altı\p{L}*` + who)
	ageUnder      = regexp.MustCompile(`(?i)en fazla (\d+) yaş\p{L}*(?: olan\p{L}*)?` + who)
	spendWords    = regexp.MustCompile(`(?i)(?:toplam )?en az ([\d.]+) TL harca\p{L}+` + who)
	happened      = regexp.MustCompile(`(?i)^(?:[ae]n|m[ıi]ş)`)       // how a verb says that it happened
	negated       = regexp.MustCompile(`(?i)^m[ae](?:y[ae]n|m[ıi]ş)`) // and that it did not
	// What between the cart and the last verb says that no cart was left:
	// nothing was bought at all, or nothing was put into the cart.
	noCart        = regexp.MustCompile(`(?i) (?:h[iıİI]ç|\p{L}+m[ae](?:y[ae]n|m[ıi]ş)\p{L}*)(?: |$)`)
	everyoneWords = regexp.MustCompile(`(?i)(?:bütün|tüm) (?:müşteri|üye|kullanıcı)\p{L}*|herkes\p{L}*`)
	offerWords    = regexp.MustCompile(`(?i)((?:%\s?\d+|yüzde \d+|[\d.]+ TL)(?:['’]\p{L}+)?(?: \p{L}*indirim\p{L}*)?)(?: hatırlatma\p{L}*)?`)
	codeWords     = regexp.MustCompile(`(?i:kod\p{L}*):? ?([A-ZÇĞİÖŞÜ]+[0-9]+)`)
	endWords      = regexp.MustCompile(`(?i)son gün (\d+ \p{L}+)`)
	channelWords  = regexp.MustCompile(`(?i)(sms|e-?posta|e-?mail)(?:\p{L}*)(?: ile)?`)
	toneWords     = regexp.MustCompile(`(?i)` + manner + `(?:(?:,| ve| ama) ` + manner + `)*(?: bir (?:dil|ton|üslup)\p{L}*| olsun)`)
	orWords       = regexp.MustCompile(`(?i)^\s*(?:ya da|veya)\s*$`)
	signalWords   = regexp.MustCompile(`mock:\p{L}+`) // goes on to the texts
	peopleWords   = regexp.MustCompile(`(?i)[\p{L}'’]+(?: [\p{L}'’]+){0,3} (?:müşteri|üye|kullanıcı|kişi)\p{L}*`)
	// People by what they do or did: "podcast dinleyenlere", and "podcast
	// dinleyen" in front of a group that is known.
	doingWords    = regexp.MustCompile(`(?i)(?:[\p{L}'’]+ ){1,3}(?:\p{L}+(?:yan|yen|mış|miş|muş|müş)|olan|kullanan|seven|alan|eden)(?:l[ae]r\p{L}*)?`)
	categoryWords = regexp.MustCompile(`(?i)` + strings.Join(everyName(catalog.Category), "|"))
)

// everyName returns the values of a field and their other names, ready to be
// put into a pattern.
func everyName(field string) []string {
	var all []string
	for _, value := range catalog.Values(field) {
		all = append(all, value)
		all = append(all, catalog.Synonyms(field, value)...)
	}
	for i, name := range all {
		// "(?i)" does not know that İ is an i.
		all[i] = strings.ReplaceAll(regexp.QuoteMeta(name), "İ", "[İIi]")
	}
	return all
}

// names returns a pattern for the values of a field and their other names,
// one or several joined by "ve", "veya", "ya da" or a comma.
func names(field string) (*regexp.Regexp, *regexp.Regexp) {
	all := everyName(field)
	one := `(?:` + strings.Join(all, "|") + `)(?:['’]\p{L}+)?`
	return regexp.MustCompile(`(?i)` + one + `(?:(?:,| ve| veya| ya da) ` + one + `)*(?: (?:yaşayan|oturan)\p{L}*)?(?: olmayan\p{L}*)?` + who + excluded + `?`),
		regexp.MustCompile(`(?i)(?:` + strings.Join(all, "|") + `)`)
}

// excluded is how a list of names says that it means everybody else. "(?i)"
// knows the capitals of ASCII only, and İ and ı are none.
const excluded = `(?: har[iıİI]ç| d[iıİI]ş[iıİI]nda\p{L}*)`

var (
	excludes            = regexp.MustCompile(`(?i)(?: olmayan\p{L}*` + who + `|` + excluded + `)$`)
	cityWords, cityName = names(catalog.City)
	tierWords, tierName = names(catalog.LoyaltyTier)
)

// readBrief writes the answer to a brief as the audience call asks for it.
func readBrief(brief string) string {
	var all []found
	free := func(from, to int) bool {
		return !slices.ContainsFunc(all, func(f found) bool { return from < f.to && f.from < to })
	}
	// add takes every place of a pattern that no earlier pattern took, so
	// the order below is the order of preference.
	add := func(pattern *regexp.Regexp, meaning func(m []string) (found, bool)) {
		// What is taken is out of sight, so that a pattern that takes any
		// words begins behind it and not inside it.
		rest := []byte(brief)
		for _, f := range all {
			for i := f.from; i < f.to; i++ {
				rest[i] = '.'
			}
		}
		for _, at := range pattern.FindAllStringSubmatchIndex(string(rest), -1) {
			m := make([]string, len(at)/2)
			for i := range m {
				if at[2*i] >= 0 {
					m[i] = brief[at[2*i]:at[2*i+1]]
				}
			}
			if !free(at[0], at[1]) || !whole(brief, at[0], at[1]) {
				continue
			}
			if f, ok := meaning(m); ok {
				f.from, f.to = at[0], at[1]
				if f.verdict == "" {
					f.verdict = "mapped"
				}
				all = append(all, f)
			}
		}
	}
	condition := func(c segment.Condition) (found, bool) {
		return found{role: "audience", conditions: []segment.Condition{c}}, true
	}

	add(cartWords, func(m []string) (found, bool) {
		if categoryWords.MatchString(m[0]) {
			return found{role: "audience", verdict: "unsupported", note: "Terk edilmiş sepet için kategori seçilemiyor."}, true
		}
		if noCart.MatchString(m[3]) {
			return found{role: "audience", verdict: "unclear", note: "Mock bunu terk edilmiş sepet olarak okuyamıyor."}, true
		}
		return condition(segment.Condition{Type: segment.CartAbandoned, WithinDays: days(m[1], m[2])})
	})
	event := func(kind string, order func(m []string) []string) func(m []string) (found, bool) {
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
	add(purchaseWords, event(segment.Purchase, func(m []string) []string { return m }))
	// The count and the "hiç" can stand on either side of the site.
	add(visitWords, event(segment.Visit, func(m []string) []string {
		return []string{m[0], m[1], m[2], m[3] + m[5], m[4] + m[6], m[7]}
	}))
	list := func(field string, name *regexp.Regexp) func(m []string) (found, bool) {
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
	add(cityWords, list(catalog.City, cityName))
	add(tierWords, list(catalog.LoyaltyTier, tierName))
	number := func(field, operator string, moved int64) func(m []string) (found, bool) {
		return func(m []string) (found, bool) {
			n, err := strconv.ParseInt(strings.ReplaceAll(m[1], ".", ""), 10, 64)
			n += moved
			return found{role: "audience", conditions: []segment.Condition{{Type: segment.Number, Field: field, Operator: operator, Value: &n}}}, err == nil
		}
	}
	add(ageUnder, number(segment.Age, segment.AtMost, 0))
	add(ageBelow, number(segment.Age, segment.AtMost, -1))
	add(ageOver, number(segment.Age, segment.AtLeast, 0))
	add(spendWords, number(segment.LifetimeSpend, segment.AtLeast, 0))
	add(everyoneWords, func([]string) (found, bool) { return found{role: "audience", everyone: true}, true })

	var discount, code, ends *string
	keep := func(to **string, value string) (found, bool) {
		if *to == nil {
			*to = &value
		}
		return found{role: "offer"}, true
	}
	add(codeWords, func(m []string) (found, bool) { return keep(&code, m[1]) })
	add(endWords, func(m []string) (found, bool) { return keep(&ends, m[1]) })
	add(offerWords, func(m []string) (found, bool) { return keep(&discount, m[1]) })
	var channels []string
	add(channelWords, func(m []string) (found, bool) {
		channel := "email"
		if strings.EqualFold(m[1], "sms") {
			channel = "sms"
		}
		if !slices.Contains(channels, channel) {
			channels = append(channels, channel)
		}
		return found{role: "channel"}, true
	})
	add(toneWords, func([]string) (found, bool) { return found{role: "tone"}, true })
	add(signalWords, func([]string) (found, bool) { return found{role: "tone"}, true })
	// Whoever is left is somebody the mock does not know.
	add(peopleWords, func(m []string) (found, bool) {
		return found{role: "audience", verdict: "unsupported", note: "Mock bu ifadeyi tanımıyor."}, true
	})
	add(doingWords, func([]string) (found, bool) {
		return found{role: "audience", verdict: "unsupported", note: "Mock bu ifadeyi tanımıyor."}, true
	})
	slices.SortFunc(all, func(a, b found) int { return a.from - b.from })
	// The mock joins its conditions with "all". Two of them with an "or"
	// between them mean more people than that, so the second one is asked about.
	has := make([]bool, len(all))
	for i, f := range all {
		has[i] = len(f.conditions) > 0
	}
	for i := 1; i < len(all); i++ {
		if has[i-1] && has[i] && orWords.MatchString(brief[all[i-1].to:all[i].from]) {
			all[i].conditions, all[i].verdict, all[i].note = nil, "unclear", "Mock iki koşulu “ya da” ile birleştiremiyor."
		}
	}
	if len(channels) == 0 {
		channels = []string{"sms", "email"}
	}

	type phrase struct {
		Text         string   `json:"source_phrase"`
		Role         string   `json:"role"`
		Note         string   `json:"note"`
		ConditionIDs []string `json:"condition_ids"`
		Verdict      string   `json:"verdict"`
	}
	phrases, conditions, everyone := []phrase{}, []map[string]any{}, false
	filtered := slices.ContainsFunc(all, func(f found) bool { return len(f.conditions) > 0 })
	for _, f := range all {
		p := phrase{Text: brief[f.from:f.to], Role: f.role, Note: f.note, ConditionIDs: []string{}, Verdict: f.verdict}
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
		"criteria": phrases, "scope": "filtered", "rule": nil, "channels": channels,
		"offer": map[string]*string{"discount": discount, "code": code, "ends": ends},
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
