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
	window = `(?:son (\d+) (gün|hafta|ay)\p{L}* )?`
	times  = `(?:en az (\d+) kez )?`
	who    = `(?: (?:müşteri|üye|kullanıcı)\p{L}*)?`
	are    = `(?: ol(?:an|mayan)\p{L}*)?` + who
	amount = `([\d.]+(?:,\d+)?) TL`
	spent  = `harca(?:yan|mış)\p{L}*` + who // and not "harcamayan"
	manner = `(?:samimi|resmi|nazik|eğlenceli|kısa)`
)

var (
	cartWords     = regexp.MustCompile(`(?i)` + window + `sepet\p{L}*((?: \p{L}+){0,3}?) (?:almayan|(?:alışveriş|satın alma|ödeme) yapmayan|bırakan|unutan|tamamlamayan)\p{L}*` + who)
	purchaseWords = regexp.MustCompile(`(?i)` + window + times + `(hiç )?(?:alışveriş yap|satın alma yap|satın al)(\p{L}+)` + who)
	visitWords    = regexp.MustCompile(`(?i)` + window + times + `(hiç )?site\p{L}* ` + times + `(hiç )?(?:ziyaret e[dt]|gir)(\p{L}+)` + who)
	notThem       = regexp.MustCompile(`(?i) olmayan`)
	ageOver       = regexp.MustCompile(`(?i)(\d+) yaş(?: ve)? (?:üstü|üzeri)\p{L}*` + are)
	ageAbove      = regexp.MustCompile(`(?i)(\d+) yaş(?:ından büyük\p{L}*|ın (?:üst|üzer)\p{L}+)` + are)
	ageBelow      = regexp.MustCompile(`(?i)(\d+) yaş(?:(?:ın)? altı\p{L}*|ından küçük\p{L}*)` + are)
	ageUnder      = regexp.MustCompile(`(?i)en fazla (\d+) yaş\p{L}*` + are)
	spendWords    = regexp.MustCompile(`(?i)(?:toplam )?en az ` + amount + ` ` + spent)
	spendAbove    = regexp.MustCompile(`(?i)(?:toplam )?` + amount + `['’]?den fazla ` + spent)
	spendBelow    = regexp.MustCompile(`(?i)(?:toplam )?` + amount + `['’]?den az ` + spent)
	spendBetween  = regexp.MustCompile(`(?i)(?:toplam )?` + amount + `['’]?den fazla(?:,| ve|, ama| ama) ` + amount + `['’]?den az ` + spent)
	happened      = regexp.MustCompile(`(?i)^(?:[ae]n|m[ıi]ş)`)       // how a verb says that it happened
	negated       = regexp.MustCompile(`(?i)^m[ae](?:y[ae]n|m[ıi]ş)`) // and that it did not
	// What between the cart and the last verb says that no cart was left:
	// nothing was bought at all, or nothing was put into the cart.
	noCart        = regexp.MustCompile(`(?i) (?:h[iıİI]ç|\p{L}+m[ae](?:y[ae]n|m[ıi]ş)\p{L}*)(?: |$)`)
	everyoneWords = regexp.MustCompile(`(?i)(?:bütün|tüm) (?:müşteri|üye|kullanıcı)\p{L}*|herkes\p{L}*`)
	offerWords    = regexp.MustCompile(`(?i)((?:%\s?\d+|yüzde \d+|[\d.]+(?:,\d+)? TL)(?:['’]\p{L}+)?(?: \p{L}*indirim\p{L}*)?)(?: hatırlatma\p{L}*)?`)
	codeWords     = regexp.MustCompile(`(?i:kod\p{L}*):? ?([A-ZÇĞİÖŞÜ]+[0-9]+)`)
	endWords      = regexp.MustCompile(`(?i)son gün (\d+ \p{L}+)`)
	channelWords  = regexp.MustCompile(`(?i)(sms|e-?posta|e-?mail)(?:\p{L}*)(?: ile)?`)
	toneWords     = regexp.MustCompile(`(?i)` + manner + `(?:(?:,| ve| ama) ` + manner + `)*(?: bir (?:dil|ton|üslup)\p{L}*| olsun)`)
	orWords       = regexp.MustCompile(`(?i)^\s*(?:ya da|veya)\s*$`)
	signalWords   = regexp.MustCompile(`mock:\p{L}+`) // goes on to the texts
	peopleWords   = regexp.MustCompile(`(?i)[\p{L}'’]+(?: [\p{L}'’]+){0,3} (?:müşteri|üye|kullanıcı|kişi)\p{L}*`)
	// People by what they do or did: "podcast dinleyenlere", and "podcast
	// dinleyen" in front of a group that is known.
	doingWords     = regexp.MustCompile(`(?i)(?:[\p{L}'’]+ ){1,3}(?:\p{L}+(?:yan|yen|mış|miş|muş|müş)|olan|kullanan|seven|alan|eden)(?:l[ae]r\p{L}*)?`)
	fromThereWords = regexp.MustCompile(`(?i)\p{L}+['’][dt][ae]kil[ae]r\p{L}*`) // "Samsun'dakilere"
	categoryWords  = regexp.MustCompile(`(?i)` + strings.Join(everyName(catalog.Category), "|"))
)

// What can stand right in front of a phrase about the audience, and right
// behind one, and is about the audience too. The first group is the words.
var (
	// "Samsun'daki", "Ege bölgesindeki", and with a word more: "Samsun'daki
	// sadık gold üyelere".
	placeInFront = regexp.MustCompile(`((?:\p{Lu}[\p{L}'’]* )?(?i:\p{L}+['’][dt][ae]ki(?: \p{L}+)?|\p{L}+[dt][ae]ki)) (?i:(?:bütün|tüm) )?$`)
	townInFront  = regexp.MustCompile(`(\p{Lu}\p{L}+l[ıiuü]) $`) // "Samsunlu"
	// "Diyarbakır ve" in front of "İzmir'deki", and "Diyarbakır," in front of
	// "Bursa ve İzmir'deki".
	joinedInFront = regexp.MustCompile(`(\p{Lu}\p{L}+(?:, \p{Lu}\p{L}+)*) (?:ve|veya|ya da|ile) $`)
	listedInFront = regexp.MustCompile(`(\p{Lu}\p{L}+(?:, \p{Lu}\p{L}+)*), $`)
	severalNames  = regexp.MustCompile(`,| (?:ve|veya|ya da) `)
	// A phrase that says already whom it is about, or only where: "gold
	// üyelere", "alışveriş yapanlara", "İstanbul'da". Any other waits for
	// somebody behind it: "Bursa'daki", "gold üye olan", "alışveriş yapan".
	closed = regexp.MustCompile(`(?i)(?:l[ae]r(?:[ıi]\p{L}*|[ae])?|(?:müşteri|üye|kullanıcı)\p{L}+|['’][dt][ae])$`)
	// The words behind it, up to a mark, a number or what is known.
	wordsBehind = regexp.MustCompile(`^(?: \p{L}+)+`)
	inPlural    = regexp.MustCompile(`(?i)l[ae]r(?:[ıi]m[ıi]z)?(?:[ae]|[ıi])?$`) // "öğrencilerimize"
	// Words that join two groups or say nothing about them.
	small = regexp.MustCompile(`(?i)^(?:ve|veya|ya|da|de|ile|ama|hem|olup|için|özel|bütün|tüm|değerli|sevgili|ayrıca|aynı|zamanda|\p{L}*müşteri\p{L}*|üye\p{L}*|kullanıcı\p{L}*|kişi\p{L}*)$`)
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

// excluded is how a list of names says that it means everybody else. "(?i)"
// knows the capitals of ASCII only, and İ and ı are none.
const excluded = `(?: har[iıİI]ç| d[iıİI]ş[iıİI]nda\p{L}*)`

var (
	excludes            = regexp.MustCompile(`(?i)(?: olmayan\p{L}*` + who + `|` + excluded + `)$`)
	cityWords, cityName = names(catalog.City)
	tierWords, tierName = names(catalog.LoyaltyTier)
)
