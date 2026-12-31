package segment

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func days(n int) *int { return &n }

func count(n int) *int { return &n }

func number(n int64) *int64 { return &n }

func filtered(match Match, conditions ...Condition) Segment {
	return Segment{Scope: Filtered, Rule: &Rule{Match: match, Conditions: conditions}}
}

// The moment the examples are counted for: noon in Turkey.
func noon(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 12, 30, 12, 0, 0, 0, zone())
}

// The code counts days in Turkey with a fixed offset and reads no zone
// data. The image of these tests has the zone database, so here the two can
// be compared: in winter, in summer, around the days on which Europe moves
// its clocks, and now. If Turkey ever changes its clocks again, this fails.
func TestTheFixedOffsetIsWhatTheZoneDatabaseSays(t *testing.T) {
	database, err := time.LoadLocation(Zone)
	if err != nil {
		t.Fatalf("the test image has no zone database: %v", err)
	}
	moments := []time.Time{
		time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC),
		time.Date(2027, 3, 28, 1, 30, 0, 0, time.UTC),
		time.Date(2027, 10, 31, 1, 30, 0, 0, time.UTC),
		time.Now(),
	}
	for _, moment := range moments {
		_, want := moment.In(database).Zone()
		if _, got := moment.In(zone()).Zone(); got != want {
			t.Errorf("at %v the code is %d seconds ahead of UTC, the zone database says %d", moment, got, want)
		}
	}
}

// A rule that uses every type of condition, and is right.
func everyKind() Segment {
	return filtered(All,
		Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"İstanbul", "Ankara"}},
		Condition{ID: "c2", Type: Number, Field: Age, Operator: AtLeast, Value: number(26)},
		Condition{ID: "c3", Type: Number, Field: LifetimeSpend, Operator: AtLeast, Value: number(5000)},
		Condition{ID: "c4", Type: Event, Event: Purchase, Operator: Happened, MinCount: count(2), Category: "elektronik"},
		Condition{ID: "c5", Type: Event, Event: Visit, Operator: NotHappened, WithinDays: days(14)},
		Condition{ID: "c6", Type: CartAbandoned, WithinDays: days(7)},
	)
}

func TestCheckAcceptsEveryKindOfCondition(t *testing.T) {
	checked, problems := Check(everyKind())
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	// The purchase condition named no window: it gets the default, and the mark.
	c4 := checked.Rule.Conditions[3]
	if c4.WithinDays == nil || *c4.WithinDays != DefaultWindowDays || !c4.WindowAssumed {
		t.Errorf("a condition without a window got %v, assumed %v; want %d days, assumed", c4.WithinDays, c4.WindowAssumed, DefaultWindowDays)
	}
	// One that named its window keeps it, without the mark.
	if c5 := checked.Rule.Conditions[4]; *c5.WithinDays != 14 || c5.WindowAssumed {
		t.Errorf("a condition with a window of 14 days got %d, assumed %v", *c5.WithinDays, c5.WindowAssumed)
	}
	// A stored rule is checked again when it is read, and must come out the same.
	again, problems := Check(checked)
	if len(problems) > 0 {
		t.Fatalf("a checked segment has problems when it is checked again: %v", problems)
	}
	if !reflect.DeepEqual(again, checked) {
		t.Errorf("a checked segment changed when it was checked again:\n%+v\n%+v", again.Rule, checked.Rule)
	}
}

func TestCheckDoesNotChangeItsArgument(t *testing.T) {
	s := filtered(All, Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"istanbul"}})
	checked, _ := Check(s)
	if got := s.Rule.Conditions[0].Values[0]; got != "istanbul" {
		t.Errorf("Check changed the value of its argument to %q", got)
	}
	if got := checked.Rule.Conditions[0].Values[0]; got != "İstanbul" {
		t.Errorf("the checked value is %q, want the catalogue's spelling İstanbul", got)
	}
}

func TestCheckWritesTheSpellingOfTheCatalogue(t *testing.T) {
	checked, problems := Check(filtered(Any,
		Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"istanbul", "ISTANBUL", "Antep"}},
		Condition{ID: "c2", Type: Attribute, Field: "loyalty_tier", Operator: NotIn, Values: []string{"altın"}},
		Condition{ID: "c3", Type: Event, Event: CartAdd, Operator: Happened, WithinDays: days(10), Category: "Teknoloji"},
	))
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	// The same city twice is one value.
	if got := strings.Join(checked.Rule.Conditions[0].Values, ","); got != "İstanbul,Gaziantep" {
		t.Errorf("cities: %s, want İstanbul,Gaziantep", got)
	}
	if got := checked.Rule.Conditions[1].Values[0]; got != "gold" {
		t.Errorf("tier: %s, want gold", got)
	}
	if got := checked.Rule.Conditions[2].Category; got != "elektronik" {
		t.Errorf("category: %s, want elektronik", got)
	}
}

func TestCheckRefuses(t *testing.T) {
	city := Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"İstanbul"}}
	many := make([]Condition, MaxConditions+1)
	for i := range many {
		many[i] = city
		many[i].ID = "c" + string(rune('a'+i))
	}
	cases := []struct {
		name string
		s    Segment
		kind string
		id   string
	}{
		{"an unknown scope", Segment{Scope: "some"}, Invalid, ""},
		{"a filter without a rule", Segment{Scope: Filtered}, Invalid, ""},
		{"a filter without a condition", filtered(All), Invalid, ""},
		{"everyone with a rule", Segment{Scope: Everyone, Rule: &Rule{Match: All, Conditions: []Condition{city}}}, Invalid, ""},
		{"an unknown match", filtered("some", city), Invalid, ""},
		{"more conditions than the limit", filtered(All, many...), Invalid, ""},
		{"a condition without an id", filtered(All, Condition{Type: Attribute, Field: "city", Operator: In, Values: []string{"İstanbul"}}), Invalid, ""},
		{"an id used twice", filtered(All, city, city), Invalid, "c1"},
		{"an unknown type", filtered(All, Condition{ID: "c1", Type: "sql"}), Invalid, "c1"},

		{"a city the catalogue does not have", filtered(All, Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"İstanbul", "Trabzon"}}), UnknownValue, "c1"},
		{"a label that is not a tier", filtered(All, Condition{ID: "c1", Type: Attribute, Field: "loyalty_tier", Operator: In, Values: []string{"sadık müşteri"}}), UnknownValue, "c1"},
		{"a category the catalogue does not have", filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase, Operator: Happened, Category: "oyuncak"}), UnknownValue, "c1"},
		{"the category of a visit", filtered(All, Condition{ID: "c1", Type: Event, Event: Visit, Operator: NotHappened, WithinDays: days(30), Category: "elektronik"}), UnknownValue, "c1"},
		{"an attribute that is no attribute", filtered(All, Condition{ID: "c1", Type: Attribute, Field: "email", Operator: In, Values: []string{"a@example.com"}}), Invalid, "c1"},
		{"an attribute compared like a number", filtered(All, Condition{ID: "c1", Type: Attribute, Field: "city", Operator: AtLeast, Values: []string{"İstanbul"}}), Invalid, "c1"},
		{"an attribute without a value", filtered(All, Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In}), Invalid, "c1"},
		{"an attribute with a window", filtered(All, Condition{ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"İstanbul"}, WithinDays: days(30)}), Invalid, "c1"},

		{"a number that is no number", filtered(All, Condition{ID: "c1", Type: Number, Field: "city", Operator: AtLeast, Value: number(1)}), Invalid, "c1"},
		{"a number compared in a way there is none", filtered(All, Condition{ID: "c1", Type: Number, Field: Age, Operator: "above", Value: number(1)}), Invalid, "c1"},
		{"a number without a value", filtered(All, Condition{ID: "c1", Type: Number, Field: Age, Operator: AtLeast}), Invalid, "c1"},
		{"a number below zero", filtered(All, Condition{ID: "c1", Type: Number, Field: LifetimeSpend, Operator: AtMost, Value: number(-1)}), Invalid, "c1"},
		{"an age nobody has", filtered(All, Condition{ID: "c1", Type: Number, Field: Age, Operator: AtLeast, Value: number(MaxAge + 1)}), Invalid, "c1"},
		{"a number with in", filtered(All, Condition{ID: "c1", Type: Number, Field: Age, Operator: In, Value: number(30)}), Invalid, "c1"},

		{"an unknown event", filtered(All, Condition{ID: "c1", Type: Event, Event: "refund", Operator: Happened}), Invalid, "c1"},
		{"an event without an operator", filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase}), Invalid, "c1"},
		{"a window of no days", filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase, Operator: Happened, WithinDays: days(0)}), Invalid, "c1"},
		{"a window longer than the limit", filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase, Operator: Happened, WithinDays: days(MaxWindowDays + 1)}), Invalid, "c1"},
		{"a count of zero", filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase, Operator: Happened, MinCount: count(0)}), Invalid, "c1"},
		{"a count with not_happened", filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase, Operator: NotHappened, MinCount: count(2)}), Invalid, "c1"},
		{"an event with a city", filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase, Operator: Happened, Field: "city", Values: []string{"İstanbul"}}), Invalid, "c1"},
		{"the mark of an assumed window on another window", filtered(All, Condition{ID: "c1", Type: Event, Event: Purchase, Operator: Happened, WithinDays: days(7), WindowAssumed: true}), Invalid, "c1"},

		{"an abandoned cart with a category", filtered(All, Condition{ID: "c1", Type: CartAbandoned, WithinDays: days(7), Category: "elektronik"}), Invalid, "c1"},
		{"an abandoned cart with an operator", filtered(All, Condition{ID: "c1", Type: CartAbandoned, Operator: Happened}), Invalid, "c1"},
	}
	for _, c := range cases {
		_, problems := Check(c.s)
		found := false
		for _, p := range problems {
			found = found || (p.Kind == c.kind && p.ConditionID == c.id)
		}
		if !found {
			t.Errorf("%s: want a problem of kind %s for condition %q, got %v", c.name, c.kind, c.id, problems)
		}
		if _, err := Compile(c.s, noon(t)); err == nil {
			t.Errorf("%s: Compile made a query for it", c.name)
		}
	}
}

// One struct holds the fields of every kind of condition, so the compiler
// accepts any mix of them. A field that the kind does not have must be
// refused: ignored, it would let a rule say more than is applied.
func TestCheckRefusesAFieldTheKindDoesNotHave(t *testing.T) {
	valid := map[string]Condition{
		Attribute:     {ID: "c1", Type: Attribute, Field: "city", Operator: In, Values: []string{"İstanbul"}},
		Number:        {ID: "c1", Type: Number, Field: Age, Operator: AtLeast, Value: number(30)},
		Event:         {ID: "c1", Type: Event, Event: Purchase, Operator: Happened, WithinDays: days(30)},
		CartAbandoned: {ID: "c1", Type: CartAbandoned, WithinDays: days(30)},
	}
	set := map[string]func(*Condition){
		"field":          func(c *Condition) { c.Field = "city" },
		"operator":       func(c *Condition) { c.Operator = In },
		"values":         func(c *Condition) { c.Values = []string{"İstanbul"} },
		"value":          func(c *Condition) { c.Value = number(1) },
		"event":          func(c *Condition) { c.Event = Purchase },
		"within_days":    func(c *Condition) { c.WithinDays = days(30) },
		"window_assumed": func(c *Condition) { c.WindowAssumed = true },
		"min_count":      func(c *Condition) { c.MinCount = count(2) },
		"category":       func(c *Condition) { c.Category = "giyim" },
	}
	foreign := map[string][]string{
		Attribute:     {"value", "event", "within_days", "window_assumed", "min_count", "category"},
		Number:        {"values", "event", "within_days", "window_assumed", "min_count", "category"},
		Event:         {"field", "values", "value"},
		CartAbandoned: {"field", "operator", "values", "value", "event", "min_count", "category"},
	}
	for kind, condition := range valid {
		if _, problems := Check(filtered(All, condition)); len(problems) > 0 {
			t.Fatalf("the %s condition these rows start from is wrong itself: %v", kind, problems)
		}
		for _, field := range foreign[kind] {
			with := condition
			set[field](&with)
			if _, problems := Check(filtered(All, with)); len(problems) == 0 {
				t.Errorf("a %s condition with %s passed the check", kind, field)
			}
		}
	}
}

// A limit is itself allowed, and the next number is not.
func TestCheckLimits(t *testing.T) {
	cases := []struct {
		name string
		c    Condition
		ok   bool
	}{
		{"the longest window", Condition{ID: "c1", Type: Event, Event: Visit, Operator: Happened, WithinDays: days(MaxWindowDays)}, true},
		{"a day more", Condition{ID: "c1", Type: Event, Event: Visit, Operator: Happened, WithinDays: days(MaxWindowDays + 1)}, false},
		{"a window of one day", Condition{ID: "c1", Type: CartAbandoned, WithinDays: days(1)}, true},
		{"a window of no days", Condition{ID: "c1", Type: CartAbandoned, WithinDays: days(0)}, false},
		{"the highest count", Condition{ID: "c1", Type: Event, Event: Visit, Operator: Happened, MinCount: count(MaxCount)}, true},
		{"one more", Condition{ID: "c1", Type: Event, Event: Visit, Operator: Happened, MinCount: count(MaxCount + 1)}, false},
		{"a count of one", Condition{ID: "c1", Type: Event, Event: Visit, Operator: Happened, MinCount: count(1)}, true},
		{"the highest age", Condition{ID: "c1", Type: Number, Field: Age, Operator: AtMost, Value: number(MaxAge)}, true},
		{"a year more", Condition{ID: "c1", Type: Number, Field: Age, Operator: AtMost, Value: number(MaxAge + 1)}, false},
		{"an age of zero", Condition{ID: "c1", Type: Number, Field: Age, Operator: AtLeast, Value: number(0)}, true},
		{"a spend above any age", Condition{ID: "c1", Type: Number, Field: LifetimeSpend, Operator: AtLeast, Value: number(1000000)}, true},
	}
	for _, c := range cases {
		if _, problems := Check(filtered(All, c.c)); (len(problems) == 0) != c.ok {
			t.Errorf("%s: problems %v, want none: %v", c.name, problems, c.ok)
		}
	}
	// Fifteen conditions are a rule, and the tests above refuse sixteen.
	most := make([]Condition, MaxConditions)
	for i := range most {
		most[i] = Condition{ID: "c" + strconv.Itoa(i), Type: CartAbandoned}
	}
	if _, problems := Check(filtered(Any, most...)); len(problems) > 0 {
		t.Errorf("%d conditions: %v", MaxConditions, problems)
	}
}

func TestSentence(t *testing.T) {
	checked, problems := Check(everyKind())
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	want := strings.Join([]string{
		"Aşağıdaki koşulların hepsini sağlayan müşteriler:",
		"- şehri İstanbul ya da Ankara olanlar (şehri kayıtlı olmayan müşteri bu koşula uymaz)",
		"- yaşı en az 26 olanlar (26 dahil)",
		"- toplam harcaması en az 5.000 TL olanlar (5.000 TL dahil)",
		"- son 30 günde (30 Kasım 2026 ve sonrası; süre belirtilmedi, sistem 30 gün varsaydı) elektronik kategorisinde en az 2 kez satın alma yapanlar",
		"- son 14 günde (16 Aralık 2026 ve sonrası) hiç ziyaret etmeyenler",
		"- son 7 günde (23 Aralık 2026 ve sonrası) sepete ürün ekleyip sonrasında satın almayanlar (son sepete eklemeden sonra satın alma yok; daha eski bir satın alma kişiyi dışlamaz)",
	}, "\n")
	if got := Sentence(checked, noon(t)); got != want {
		t.Errorf("the sentence is\n%s\nwant\n%s", got, want)
	}

	other, problems := Check(filtered(Any,
		Condition{ID: "c1", Type: Attribute, Field: "city", Operator: NotIn, Values: []string{"İstanbul", "Ankara", "İzmir"}},
		Condition{ID: "c2", Type: Attribute, Field: "language", Operator: In, Values: []string{"en"}},
		Condition{ID: "c2b", Type: Attribute, Field: "language", Operator: NotIn, Values: []string{"tr", "en"}},
		Condition{ID: "c3", Type: Attribute, Field: "loyalty_tier", Operator: In, Values: []string{"gold", "platinum"}},
		Condition{ID: "c4", Type: Number, Field: Age, Operator: AtMost, Value: number(25)},
		Condition{ID: "c5", Type: Number, Field: LifetimeSpend, Operator: AtMost, Value: number(1250000)},
		Condition{ID: "c6", Type: Event, Event: CartAdd, Operator: Happened, WithinDays: days(3)},
		Condition{ID: "c7", Type: Event, Event: Purchase, Operator: NotHappened, WithinDays: days(90), Category: "giyim"},
		Condition{ID: "c8", Type: Event, Event: Visit, Operator: Happened, WithinDays: days(60), MinCount: count(3)},
		Condition{ID: "c9", Type: Event, Event: CartAdd, Operator: NotHappened, WithinDays: days(5)},
		Condition{ID: "c10", Type: Event, Event: Visit, Operator: NotHappened, WithinDays: days(5)},
		Condition{ID: "c11", Type: Event, Event: Purchase, Operator: Happened, WithinDays: days(5)},
	))
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	want = strings.Join([]string{
		"Aşağıdaki koşullardan en az birini sağlayan müşteriler:",
		"- şehri İstanbul, Ankara ya da İzmir olmayanlar (şehri kayıtlı olmayan müşteri bu koşula uymaz)",
		"- dili İngilizce olanlar",
		"- dili Türkçe ya da İngilizce olmayanlar",
		"- sadakat seviyesi gold ya da platinum olanlar",
		"- yaşı en çok 25 olanlar (25 dahil)",
		"- toplam harcaması en çok 1.250.000 TL olanlar (1.250.000 TL dahil)",
		"- son 3 günde (27 Aralık 2026 ve sonrası) en az 1 kez sepete ürün ekleyenler",
		"- son 90 günde (1 Ekim 2026 ve sonrası) giyim kategorisinde hiç satın alma yapmayanlar",
		"- son 60 günde (31 Ekim 2026 ve sonrası) en az 3 kez ziyaret edenler",
		"- son 5 günde (25 Aralık 2026 ve sonrası) sepete hiç ürün eklemeyenler",
		"- son 5 günde (25 Aralık 2026 ve sonrası) hiç ziyaret etmeyenler",
		"- son 5 günde (25 Aralık 2026 ve sonrası) en az 1 kez satın alma yapanlar",
	}, "\n")
	if got := Sentence(other, noon(t)); got != want {
		t.Errorf("the sentence is\n%s\nwant\n%s", got, want)
	}

	if got := Sentence(Segment{Scope: Everyone}, noon(t)); got != "Bütün müşteriler." {
		t.Errorf("the sentence for everyone is %q", got)
	}
}

// The marketer reads whether the number itself counts.
func TestTheSentenceOfABoundThatIsLeftOut(t *testing.T) {
	for want, c := range map[string]Condition{
		"40 yaşından büyük olanlar (40 dahil değil)":                           {Field: Age, Operator: MoreThan, Value: number(40)},
		"18 yaşından küçük olanlar (18 dahil değil)":                           {Field: Age, Operator: LessThan, Value: number(18)},
		"toplam harcaması 10.000 TL'den fazla olanlar (10.000 TL dahil değil)": {Field: LifetimeSpend, Operator: MoreThan, Value: number(10000)},
		"toplam harcaması 500 TL'den az olanlar (500 TL dahil değil)":          {Field: LifetimeSpend, Operator: LessThan, Value: number(500)},
	} {
		c.ID, c.Type = "c1", Number
		if _, problems := Check(filtered(All, c)); len(problems) != 0 {
			t.Errorf("%s: %v", want, problems)
		}
		if got := ConditionSentence(c, noon(t)); got != want {
			t.Errorf("the sentence is %q, want %q", got, want)
		}
	}
}

// A stored answer of the model belongs to the check that let it through, which is
// known by its source. What the check accepts has to be in that file.
func TestTheSourceOfTheCheckHasItsOperators(t *testing.T) {
	if !strings.Contains(CheckSource, "comparisons = ") {
		t.Error("the operators that Check accepts are not in CheckSource")
	}
}

func TestHasCartPair(t *testing.T) {
	added := Condition{ID: "c1", Type: Event, Event: CartAdd, Operator: Happened}
	notBought := Condition{ID: "c2", Type: Event, Event: Purchase, Operator: NotHappened}
	bought := Condition{ID: "c2", Type: Event, Event: Purchase, Operator: Happened}
	cases := []struct {
		name string
		rule *Rule
		want bool
	}{
		{"added and not bought, under all", &Rule{Match: All, Conditions: []Condition{added, notBought}}, true},
		{"the same under any", &Rule{Match: Any, Conditions: []Condition{added, notBought}}, false},
		{"added and bought", &Rule{Match: All, Conditions: []Condition{added, bought}}, false},
		{"only added", &Rule{Match: All, Conditions: []Condition{added}}, false},
		{"an abandoned cart", &Rule{Match: All, Conditions: []Condition{{ID: "c1", Type: CartAbandoned}}}, false},
		{"no rule", nil, false},
	}
	for _, c := range cases {
		if got := HasCartPair(c.rule); got != c.want {
			t.Errorf("%s: HasCartPair is %v, want %v", c.name, got, c.want)
		}
	}
}

// Nothing a rule holds may reach the text of the query. Every value has to be
// an argument, so that the text is the same for İstanbul and for anything a
// model could have written instead.
func TestNoValueOfARuleIsInTheTextOfTheQuery(t *testing.T) {
	query, err := Compile(everyKind(), noon(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"İstanbul", "Ankara", "elektronik", "purchase", "visit", "cart_add", "26", "5000", "2026"} {
		if strings.Contains(query.SQL, value) {
			t.Errorf("the text of the query holds the value %q:\n%s", value, query.SQL)
		}
	}
	// Without its placeholders the text has no digit left.
	text := query.SQL
	for i := len(query.Args); i >= 1; i-- {
		text = strings.ReplaceAll(text, "$"+strconv.Itoa(i), "?")
	}
	// "select 1" is a fixed piece of an exists clause, not a value of the rule.
	text = strings.ReplaceAll(text, "select 1 from", "select one from")
	if strings.ContainsAny(text, "0123456789") {
		t.Errorf("the text of the query holds a number outside its placeholders:\n%s", text)
	}
	if strings.Count(text, "?") < len(query.Args) {
		t.Errorf("%d arguments, but the text has %d placeholders:\n%s", len(query.Args), strings.Count(text, "?"), text)
	}
	// The same rule with other values gives the same text.
	other := everyKind()
	other.Rule.Conditions[0].Values = []string{"İzmir"}
	other.Rule.Conditions[1].Value = number(40)
	other.Rule.Conditions[3].Category = "spor"
	otherQuery, err := Compile(other, noon(t))
	if err != nil {
		t.Fatal(err)
	}
	if otherQuery.SQL != query.SQL {
		t.Errorf("other values changed the text of the query:\n%s\n%s", query.SQL, otherQuery.SQL)
	}
}

func TestWindowStart(t *testing.T) {
	location := zone()
	cases := []struct {
		asOf time.Time
		days int
		want time.Time
	}{
		{noon(t), 30, time.Date(2026, 11, 30, 0, 0, 0, 0, location)},
		{noon(t), 1, time.Date(2026, 12, 29, 0, 0, 0, 0, location)},
		// Late in the evening in UTC it is already the next day in Turkey.
		{time.Date(2026, 12, 30, 22, 0, 0, 0, time.UTC), 30, time.Date(2026, 12, 1, 0, 0, 0, 0, location)},
		// Across the start of a year.
		{time.Date(2027, 1, 5, 9, 0, 0, 0, location), 7, time.Date(2026, 12, 29, 0, 0, 0, 0, location)},
	}
	for _, c := range cases {
		if got := WindowStart(c.asOf, c.days); !got.Equal(c.want) {
			t.Errorf("WindowStart(%v, %d) = %v, want %v", c.asOf, c.days, got, c.want)
		}
	}
}

// The window that a cart pair is told with is the longer one of two, in
// whichever order they stand.
func TestTheWindowOfACartPair(t *testing.T) {
	bought := func(id string, within *int) Condition {
		return Condition{ID: id, Type: Event, Event: Purchase, Operator: NotHappened, WithinDays: within}
	}
	cart := Condition{ID: "c1", Type: Event, Event: CartAdd, Operator: Happened, WithinDays: days(20)}
	for what, c := range map[string]struct {
		conditions []Condition
		want       int
	}{
		"one":               {[]Condition{cart, bought("c2", days(7))}, 7},
		"the longer first":  {[]Condition{cart, bought("c2", days(60)), bought("c3", days(10))}, 60},
		"the shorter first": {[]Condition{cart, bought("c2", days(10)), bought("c3", days(60))}, 60},
		"none is named":     {[]Condition{cart, bought("c2", nil)}, DefaultWindowDays},
		"no cart":           {[]Condition{bought("c2", days(7))}, 0},
		"no buying":         {[]Condition{cart}, 0},
	} {
		if got := CartPairDays(&Rule{Match: All, Conditions: c.conditions}); got != c.want {
			t.Errorf("%s: %d days, want %d", what, got, c.want)
		}
	}
}
