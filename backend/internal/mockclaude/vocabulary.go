package mockclaude

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/rboner/i-SCC/backend/internal/catalog"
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

const (
	or     = `(?:ya(?: )?da|ve(?: )?ya(?:hut)?|yahut)` // also as people misspell it
	window = `(?:son (\d+) (gün|hafta|ay)\p{L}* )?`
	times  = `(?:en az (\d+) kez )?`
	folks  = `(?:müşteri|üye|kullanıcı)(?:l[ae]r\p{L}*|[mydns]\p{L}*)?` // and not "üyelik"
	who    = `(?: (?:üyeli(?:k|ğ)\p{L}*|` + folks + `))?`               // but "gold üyelik"
	are    = `(?: ol(?:an|mayan)\p{L}*)?` + who
	amount = `([\d.]+(?:,\d+)?) TL`
	spend  = `harca(\p{L}+)` + who
	lately = `(?:son \d+ )?` // "son 7 günde sepetini terk eden" is one phrase
	// A time that an offer leaves out, and no people: "hafta sonu", "pazar
	// günleri", "31 Aralık". The words are whole: "Bayrampaşa" is a place.
	moments = `(?:(?:pazar|pazartesi|salı|çarşamba|perşembe|cuma|cumartesi)(?:l[ae]r(?:ı|i))?|` +
		`ocak|şubat|mart|nisan|mayıs|haziran|temmuz|ağustos|eylül|ekim|kasım|aralık|` +
		`(?:hafta)?(?:sonu|sonları)|hafta(?: )?içi|(?:gün|saat|ay|hafta|gece|akşam|tatil|bayram|tarih)(?:ı|i|ü|sı|si)?(?:l[ae]r(?:ı|i)?)?|yılbaşı|bugün|yarın)`
	manner = `(?:samimi|resmi|nazik|eğlenceli|kısa)`
)

var (
	cartWords     = turkish(window + `sepet\p{L}*((?: \p{L}+){0,3}?) (?:almayan|(?:alışveriş|satın alma|ödeme) yapmayan|bırakan|unutan|tamamlamayan)\p{L}*` + who)
	purchaseWords = turkish(window + times + `(hiç |hiç(?: )?bir (?:şey |ürün )?|hiçbirşey )?(?:alışveriş yap|satın alma yap|satın al)(\p{L}+)` + who)
	visitWords    = turkish(window + times + `(hiç )?site\p{L}* ` + times + `(hiç )?(?:ziyaret e[dt]|gir)(\p{L}+)` + who)
	notThem       = turkish(` olmayan`)
	ageOver       = turkish(`(\d+) yaş(?: ve)? (?:üstü|üzeri)\p{L}*` + are)
	ageAbove      = turkish(`(\d+) yaş(?:ından büyük\p{L}*|ın (?:üst|üzer)\p{L}+)` + are)
	ageBelow      = turkish(`(\d+) yaş(?:(?:ın)? altı\p{L}*|ından küçük\p{L}*)` + are)
	ageUnder      = turkish(`en fazla (\d+) yaş\p{L}*` + are)
	spendWords    = turkish(`(?:toplam )?en az ` + amount + ` ` + spend)
	spendAbove    = turkish(`(?:toplam )?` + amount + `['’]?den fazla ` + spend)
	spendBelow    = turkish(`(?:toplam )?` + amount + `['’]?den az ` + spend)
	spendBetween  = turkish(`(?:toplam )?` + amount + `['’]?den fazla(?:,| ve|, ama| ama) ` + amount + `['’]?den az ` + spend)
	spent         = turkish(`^(?:yan|mış)`)         // how "harca" says that it happened
	happened      = turkish(`^(?:[ae]n|miş)`)       // how another verb says so
	negated       = turkish(`^m[ae](?:y[ae]n|miş)`) // and that it did not
	// What between the cart and the last verb says that no cart was left:
	// nothing was bought at all, or nothing was put into the cart. "Hiçbir ürünü" is
	// about what is in the cart.
	noCart        = turkish(` (?:hiç(?:bir(?:şey| şey| ürün))?|hiçbir$|\p{L}+m[ae](?:y[ae]n|miş)\p{L}*)(?: |$)`)
	everyoneWords = turkish(`(?:bütün|tüm) ` + folks + `|herkes\p{L}*`)
	offerWords    = turkish(`((?:%\s?\d+|yüzde \d+|[\d.]+(?:,\d+)? TL)(?:['’]\p{L}+)?(?: \p{L}*indirim\p{L}*)?)(?: hatırlatma\p{L}*)?`)
	codeWords     = regexp.MustCompile(`(?i:kod\p{L}*):?\s*([A-ZÇĞİÖŞÜ]+[0-9]+)`)
	endWords      = turkish(`son gün (\d+ \p{L}+)`)
	channelWords  = turkish(`(sms|e-?posta|e-?mail)(?:\p{L}*)(?: ile)?`)
	toneWords     = turkish(manner + `(?:(?:,| ve| ama) ` + manner + `)*(?: bir (?:dil|ton|üslup)\p{L}*| olsun)`)
	// An "or" in the same part of a sentence as the phrase behind it: "ya da son
	// bir ayda alışveriş yapan". A mark or a new line ends what it is about.
	orWords     = turkish(`(?:^|[^\p{L}])` + or + `(?:[^\p{L}\d]*$|[^\p{L}\d]+(?:[^,.;:!?\n]|\d[.,]\d)*$)`)
	signalWords = regexp.MustCompile(`mock:\p{L}+`) // goes on to the texts
	peopleWords = turkish(lately + `[\p{L}'’]+(?: [\p{L}'’]+){0,3} (?:` + folks + `|kişil[ae]r\p{L}*)`)
	// People by what they do or did: "podcast dinleyenlere", and "podcast
	// dinleyen" in front of a group that is known.
	doingWords     = turkish(lately + `(?:[\p{L}'’]+ ){1,3}(?:\p{L}+(?:yan|yen|mış|miş|muş|müş)|olan|kullanan|seven|alan|eden)(?:l[ae]r\p{L}*)?`)
	fromThereWords = turkish(`\p{L}+['’][dt][ae]kil[ae]r\p{L}*`)                                               // "Samsun'dakilere"
	exceptWords    = turkish(`(?:son \d+ \p{L}+|hafta içi|\p{L}+(?:['’]\p{L}+)?) (?:haricinde|hariç|dışında)`) // "çalışanlarımız hariç"
	noWords        = turkish(`hariç\p{L}*|dışında\p{L}*|değil\p{L}*|\p{L}+m[ae]y[ae]n\p{L}*`)
	// "Göndermeyelim", "yollamayın", "gitmesin", and what can stand between it and
	// the people: anything in the same part of a sentence.
	unsentWords  = turkish(unsent)
	samePart     = turkish(`^(?:[^,.;:!?\n]|\d[.,]\d)*$`)
	sameSentence = turkish(`^(?:\s*|(?:[^.;:!?\n]|\d\.\d)*)$`)                       // also behind a comma
	onlyPeople   = turkish(`^ (?:(?:ol|kişi|müşteri|üye|kullanıcı|dahil)\p{L}* )*$`) // between a phrase and its "no"
	label        = regexp.MustCompile(`^\s*:\s*$`)                                   // "Hariç: gold üyeler"
	// What joins a phrase with the one behind it, and how a phrase ends that says to
	// whom: "müşterilere", "30 yaş üstüne". Any other one right in front of a group
	// says more about that: "Bursa'daki", "30 yaş altı", "alışveriş yapan".
	joins         = turkish(`^,? (?:ve|ile|` + or + `) $`)
	toWhom        = turkish(`(?:l[ae]r|(?:ı|i|u|ü)(?:n|z)|['’]y?)[ae]$`)
	categoryWords = turkish(strings.Join(everyName(catalog.Category), "|"))
	// Of an offer, and no people: what it is not for, and when it does not hold.
	goods = turkish(`^(?:` + moments + ` |bun|\p{L}*ürün|\p{L}*indirim|kampanya|kdv|kargo|vergi|` + strings.Join(everyName(catalog.Category), "|") + `)`)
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
		all[i] = regexp.QuoteMeta(name)
	}
	return all
}

// turkish compiles a pattern that takes a brief as people type it: in capitals,
// without the Turkish letters, with two spaces in a row, and stays in one line. "(?i)" alone does not
// know that İ is an i. None of these letters may stand inside brackets.
func turkish(pattern string) *regexp.Regexp {
	return regexp.MustCompile("(?i)" + strings.NewReplacer(
		"İ", "[iıİI]", "i", "[iıİI]", "ı", "[iıİI]", "ü", "[üu]", "ö", "[öo]", "ş", "[şs]", "ç", "[çc]", "ğ", "[ğg]", " ", `[^\S\n]+`,
	).Replace(pattern))
}

// ending is what can stand behind a name, and townEnding what can stand behind
// the name of a town without an apostrophe: "konyadaki", "Bursalı". "Altında"
// is not of altın, so a tier has only the first.
const (
	ending     = `(?:['’]\p{L}+)?`
	townEnding = `(?:['’]\p{L}+|[dt][ae](?:ki(?:l[ae]r\p{L}*)?)?|l(?:i|u|ü)(?:l[ae]r\p{L}*)?)?`
)

// names returns a pattern for the values of a field and their other names,
// one or several, joined by "ve", "veya", "ya da" or a comma, or only listed.
func names(field, ending string) (*regexp.Regexp, *regexp.Regexp) {
	all := everyName(field)
	one := `(?:` + strings.Join(all, "|") + `)` + ending
	return turkish(one + `(?:(?:,| ve| ` + or + `)? ` + one + `)*(?: (?:yaşayan|oturan)\p{L}*)?(?: olmayan\p{L}*)?` + who + excluded + `?`),
		turkish(`(?:` + strings.Join(all, "|") + `)`)
}

// writeText writes a text out of the offer it is given and nothing else.
// "mock:uzun" makes it too long at first, and "mock:hepuzun" also when it is
// asked to correct that.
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
	return Reply{Text: string(encoded)}
}

// Slowly answers like reply, with a pause between the pieces of a text for a
// message. Somebody looks at those while they come, and without the pause a
// text is there in a tenth of a second: nobody would see that it streams, or
// why it is written again. A reading is shown when it is whole and has none.
func Slowly(reply func(Request) Reply, pause time.Duration) func(Request) Reply {
	return func(r Request) Reply {
		answer := reply(r)
		if properties, _ := r.Schema["properties"].(map[string]any); properties["body"] != nil {
			answer.Pause = pause
		}
		return answer
	}
}

// excluded is how a list of names says that it means everybody else.
const excluded = `(?: hariç\p{L}*| dışında\p{L}*)`

// unsent is a verb for sending with a "no" in it, "göndermeyelim", "gönderemiyoruz"
// and the passive "gönderilmeyecek", together with a second one that has it and
// stands in the same part of the sentence: "göndermek hiç istemiyoruz".
//
// sends are the forms that only look like that, since "-me" makes a noun as well:
// "göndermeyi planlıyoruz", "göndermeliyiz". So is "yazma" with one of a few words
// behind it. A form that stands in neither is asked about.
//
// Every form takes the rest of its word: a match that ends inside one counts for
// nothing, and the "no" would pass.
const (
	toSend  = `(?:gönder|yolla|yaz|at|gi[td]|ilet|duyur|bildir|haber ver)(?:(?:ı|i|u|ü)[ln]|n)?`
	no      = `(?:\p{L}{3,}m(?:(?:ı|i|u|ü)yor\p{L}*|[ae]z\p{L}*|[ae]y(?:[ae]c[ae]|(?:ı|i)z)\p{L}*)|istem[ae]\p{L}*|olmaz\p{L}*|gerek yok\p{L}*)`
	unsent  = toSend + `(?:y?[ae])?m(?:[ae]\p{L}*|(?:ı|i|u|ü)yor\p{L}*)(?:[^\p{L}.,;:!?\n](?:[^.,;:!?\n]*[^\p{L}.,;:!?\n])?` + no + `)?`
	asANoun = `k\p{L}*|l(?:ı|i)\p{L}*|l[ae]r\p{L}*|m(?:ı|i)z\p{L}*|n(?:(?:ı|i)\p{L}*)?|y(?:ı|i|[ae])|s(?:ı|i)(?:n(?:ı|i|[ae]))?`
)

var (
	sends   = turkish(`^` + toSend + `m[ae](?:` + asANoun + `)$`)
	aboutIt = turkish(`^` + toSend + `m[ae](?: (?:set|fırsat|kampanya|zaman)|d[ae]n önce)`)
)

var (
	excludes            = turkish(`(?: olmayan\p{L}*` + who + `|` + excluded + `)$`)
	excepts             = turkish(excluded + `$`)
	leavesOut           = turkish(`(?:` + excluded + `| dahil değil\p{L}*| ` + unsent + `)$`)
	cityWords, cityName = names(catalog.City, townEnding)
	tierWords, tierName = names(catalog.LoyaltyTier, ending)
)
