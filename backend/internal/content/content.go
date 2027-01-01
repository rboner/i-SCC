// Package content holds the rules of a text, and the one place where a text
// becomes the message a customer gets. A text the model wrote, one a person
// edited and one that is about to be sent pass the same function.
package content

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
)

// FirstName is the one variable a text may hold. A city is not one, on
// purpose: the endings of Turkish would be wrong for many of them.
const FirstName = "{{first_name}}"

// Neutral is what stands for the first name when there is none to use: the
// customer has none, or the address is one that several customers have.
const Neutral = "Değerli müşterimiz"

// What the system adds to every message. The number and the shop are made up.
const (
	// OptOut ends every SMS, on a line of its own.
	// Its letters are all in the alphabet of GSM: with one ı or ş in it no
	// SMS could be charged as a single part of 160 letters.
	OptOut = "\nSMS iptal: RET yaz 0000"
	// Store ends every e-mail: the one link there is.
	Store = "\n\nhttps://magaza.example"
)

// The longest a message may be, in letters, counted as the customer gets it.
const (
	MaxSMS     = 160
	MaxSubject = 80
	// MaxBody keeps a body to what an e-mail of this kind needs.
	MaxBody = 5000
)

// Text is a text for one channel, as it is written: with its variable and
// without what the system adds.
type Text struct {
	Channel string
	// Subject is empty for an SMS.
	Subject string
	Body    string
}

// Tidy brings a text to the form in which it is stored and counted: one
// Unicode form, so that a letter is one letter however it was typed, plain
// line ends, and no space around it. Nothing else is changed. A Turkish
// letter is never replaced to save room.
func Tidy(t Text) Text {
	clean := func(s string) string {
		return strings.TrimSpace(strings.ReplaceAll(norm.NFC.String(s), "\r\n", "\n"))
	}
	return Text{Channel: t.Channel, Subject: clean(t.Subject), Body: clean(t.Body)}
}

// Render returns the subject and the body as one customer gets them. name is
// the first name to use, or empty for the neutral one.
func Render(t Text, name string) (subject, body string) {
	if name = called(name); name == "" {
		name = Neutral
	}
	subject, body = strings.ReplaceAll(t.Subject, FirstName, name), strings.ReplaceAll(t.Body, FirstName, name)
	if t.Channel == broker.SMS {
		return "", body + OptOut
	}
	return subject, body + Store
}

// called is a first name as it stands in a message. It comes from the data of
// a customer and not from a text that was checked, so nothing of it may break
// a line: in the subject of an e-mail that would begin another header.
func called(name string) string {
	return strings.Join(strings.FieldsFunc(norm.NFC.String(name), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}

// Budget is how many letters a writer has for the body of an SMS, or for the
// subject of an e-mail: what is left after the line the system adds. The
// variable counts as the longest name that will stand in its place.
func Budget(channel string) int {
	if channel == broker.SMS {
		return MaxSMS - utf8.RuneCountInString(OptOut)
	}
	return MaxSubject
}

// Longest returns the number of letters of the longest name that will stand
// in a text: one of these, or the neutral one.
func Longest(names []string) int {
	longest := utf8.RuneCountInString(Neutral)
	for _, name := range names {
		longest = max(longest, utf8.RuneCountInString(called(name)))
	}
	return longest
}

// Problem is a reason why a text cannot be sent.
type Problem struct {
	Code string `json:"code"`
	// Text says it in Turkish, for a person.
	Text string `json:"text"`
	// Affected is how many recipients the problem is about, and Example the
	// longest message among theirs. Both are for a length only.
	Affected int    `json:"affected,omitempty"`
	Example  string `json:"example,omitempty"`
}

// The codes of the problems.
const (
	Empty         = "empty"
	NoSubject     = "no_subject"
	NeedlessSubj  = "sms_with_subject"
	SubjectBreak  = "line_break_in_subject"
	OtherVariable = "unknown_variable"
	Markup        = "html"
	Link          = "link"
	Unstorable    = "unstorable"
	TooLong       = "too_long"
)

// small are the endings of an address that are words of their own as well.
const small = `net|biz|dev|online|site|link`

var (
	// Whatever looks like a variable: a pair of braces, or a single one that
	// was meant to be one. A brace has no other use in such a text.
	variable = regexp.MustCompile(`\{+[^{}]*\}*|\}+`)
	// A tag, a comment or an entity. "3 < 5" and "Siz & biz" are neither.
	markup = regexp.MustCompile(`</?[a-zA-Z][^>]*>?|<!|&[a-zA-Z]+;|&#`)
	// An address with a scheme, one that begins with www, or a name with one
	// of the endings an address here would have. "1.500 TL" and "vb." are
	// none. \b and [a-z] know the letters of ASCII only: with them
	// "ayakkabı.com" is no link, and "indirim.Coşkuyla" is one that ends in
	// ".Co". So a letter is any letter here. "Biz" is "we", and
	// "Online", "Net", "Dev", "Site" and "Link" begin a sentence too: with one
	// capital in front they are an ending only when a path, a port, a query or a
	// fragment follows.
	link = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://|(?:^|[^\p{L}\p{N}])www\.|[\p{L}\p{N}-]+\.(?:(?:com|org|info|io|co|app|me|ly|gl|tr|shop|store|xyz|example|(?-i:` + small + `|` + strings.ToUpper(small) + `))(?:$|[^\p{L}\p{N}])|(?:` + small + `)(?:/|:\d|[?#][\p{L}\p{N}]))`)
)

// unusable says whether a character is none for a message. PostgreSQL takes
// no NUL.
func unusable(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }

// Storable returns the words of a text without what cannot be stored or
// sent. A text that is refused for such a character is kept like this, for a
// person to go on with.
func Storable(s string) string {
	return strings.Map(func(r rune) rune {
		if unusable(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// Check returns what is wrong with a text for the people it goes to. names
// has the name each recipient is greeted with, empty for the neutral one;
// with no recipients the text is measured with the neutral name.
func Check(t Text, names []string) []Problem {
	return slices.Concat(checkParts(t), checkWords(t), checkLength(t, names))
}

func problem(code, format string, args ...any) Problem {
	return Problem{Code: code, Text: fmt.Sprintf(format, args...)}
}

// checkParts looks at what a text of its channel has to have.
func checkParts(t Text) []Problem {
	var out []Problem
	if t.Body == "" {
		out = append(out, problem(Empty, "Metin boş."))
	}
	switch {
	case t.Channel == broker.SMS && t.Subject != "":
		out = append(out, problem(NeedlessSubj, "SMS'in konusu olmaz."))
	case t.Channel == broker.Email && t.Subject == "":
		out = append(out, problem(NoSubject, "E-postanın konusu boş."))
	}
	return out
}

// checkWords looks for what may not stand in a text.
func checkWords(t Text) []Problem {
	var out []Problem
	if strings.ContainsFunc(t.Subject, func(r rune) bool { return r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029' }) {
		out = append(out, problem(SubjectBreak, "Konuda satır sonu olamaz."))
	}
	both := t.Subject + "\n" + t.Body
	if !utf8.ValidString(both) || strings.ContainsFunc(both, unusable) {
		out = append(out, problem(Unstorable, "Metin kullanılamayan bir karakter içeriyor."))
	}
	var others []string
	for _, v := range variable.FindAllString(strings.ReplaceAll(both, FirstName, ""), -1) {
		if !slices.Contains(others, v) {
			others = append(others, v)
		}
	}
	if len(others) > 0 {
		out = append(out, problem(OtherVariable, "Yalnızca %s kullanılabilir; metinde şu da var: %s", FirstName, strings.Join(others, ", ")))
	}
	// What stands right next to the variable stands next to a name in the
	// message: "{{first_name}}.com" is a link.
	sent := strings.ReplaceAll(both, FirstName, someName)
	written := func(found string) string {
		return strings.TrimSpace(strings.ReplaceAll(found, someName, FirstName))
	}
	if found := markup.FindString(sent); found != "" {
		out = append(out, problem(Markup, "Metin HTML içeremez: %s", written(found)))
	}
	if found := link.FindString(sent); found != "" {
		out = append(out, problem(Link, "Metin link içeremez, mağaza linkini sistem ekler: %s", written(found)))
	}
	return out
}

// someName takes the place of the variable while a text is looked at. It has
// the letters of a name and is no word that a text would have.
const someName = "Firstnamehere"

// checkLength measures a text for every recipient as they get it.
func checkLength(t Text, names []string) []Problem {
	var out []Problem
	if len(names) == 0 {
		names = []string{""}
	}
	limit, what := MaxSMS, "SMS"
	if t.Channel == broker.Email {
		limit, what = MaxSubject, "Konu"
	}
	tooLong, longest, example := 0, 0, ""
	for _, name := range names {
		subject, body := Render(t, name)
		measured := body
		if t.Channel == broker.Email {
			measured = subject
		}
		n := utf8.RuneCountInString(measured)
		if n > limit {
			tooLong++
		}
		if n > longest {
			longest, example = n, measured
		}
	}
	if tooLong > 0 {
		out = append(out, Problem{Code: TooLong, Affected: tooLong, Example: example,
			Text: fmt.Sprintf("%s %d alıcıda %d karakteri aşıyor; en uzunu %d karakter.", what, tooLong, limit, longest)})
	}
	if utf8.RuneCountInString(t.Body) > MaxBody {
		out = append(out, problem(TooLong, "Metin %d karakteri aşıyor.", MaxBody))
	}
	return out
}

// Warning is something a person has to have seen. "%100 pamuk" is a right
// text, so it stops nothing.
type Warning struct {
	Code  string `json:"code"`
	Value string `json:"value"`
	Text  string `json:"text"`
}

// The codes of the warnings.
const (
	NotOffered = "not_in_offer"
	OfferLeft  = "offer_not_in_text"
	PhoneInIt  = "phone_number"
)

// wordOrCode is a word, also one that ends in digits as a code does.
var wordOrCode = regexp.MustCompile(`\p{L}[\p{L}\p{N}-]*`)

// phone is a number that somebody could call: ten digits or more, in groups
// or in one piece, or the seven of a company's number that begins with 444. An
// amount and a code are shorter. " - " joins groups only behind a bracket:
// between two amounts it is a range. And ". " ends a sentence.
var phone = regexp.MustCompile(`\+?\(?\d(?:(?:[ ()/-]?[ ()./-]?|\) - )\d){9,}|\b444(?:[ .-]?\d){4}\b`)

// glued is a number to call that stands right behind a word: "Tel-0850 123 45
// 67", "tel5321112233", "Tel-532 111 22 33". It has the shape of a number in Turkey, and the word
// ends in a small letter: a word in capitals with digits is a code. The last
// group is there because these expressions cannot look ahead.
var glued = regexp.MustCompile(`(\p{Ll})-?((?:0[ ()./-]{0,2}|90)[2-58]\d\d(?:[ ()./-]{0,2}\d){7}|(?:90[ ()./-]{0,2})?(?:5\d\d|850)[ ()./-]{0,2}\d{3}[ ./-]?\d\d[ ./-]?\d\d|444(?:[ .-]?\d){4})(\D|$)`)

// isRow says whether what looks like a number to call is a row of sizes or ages,
// "36 38 40 42 44" or "104-110-116-122": each of up to three digits, and none
// smaller than the one before. The groups of a number to call get shorter.
func isRow(number string) bool {
	last := 0
	for _, group := range strings.FieldsFunc(number, func(r rune) bool { return !unicode.IsDigit(r) }) {
		n, err := strconv.Atoi(group)
		if err != nil || len(group) > 3 || n < last {
			return false
		}
		last = n
	}
	return !strings.HasPrefix(number, "+")
}

// twoAmounts is "12.500-15.000", which has the ten digits of a number to call.
var twoAmounts = regexp.MustCompile(`^\d{1,3}(?:\.\d{3})+ ?- ?\d{1,3}(?:\.\d{3})+$`)

// A time of day: "18:00" and "9.30", or "saat 18" without minutes.
var (
	clock  = regexp.MustCompile(`\b([01]?\d|2[0-3])[:.]([0-5]\d)\b`)
	oClock = regexp.MustCompile(`(?i)\bsaat[\s\p{Zs}]+([01]?\d|2[0-3])(?:[^\d:.\p{L}]|[:.]?$|[:.]\D)`)
)

// hours returns the times of day in a text, in one form.
func hours(text string) []string {
	var out []string
	add := func(hour, minutes string) {
		if n, err := strconv.Atoi(hour); err == nil {
			out = append(out, fmt.Sprintf("%d:%s", n, minutes))
		}
	}
	rest := audience.WithoutDays(text)
	for _, m := range clock.FindAllStringSubmatch(rest, -1) {
		add(m[1], m[2])
	}
	for _, m := range oClock.FindAllStringSubmatch(rest, -1) {
		add(m[1], "00")
	}
	return out
}

// Compare holds a text against the offer: a percentage, an amount, a code, a
// day or a promise in words that stands in one of them only, another year or
// another hour of the last day, and an offer without a number that the text does
// not mention. A telephone number belongs to no offer. A text may have one, and a
// person has to have seen it: a brief can ask for one that is not the shop's.
func Compare(t Text, offer audience.Offer) []Warning {
	var out []Warning
	offer.Discount, offer.Ends = strings.TrimSpace(offer.Discount), strings.TrimSpace(offer.Ends)
	text := norm.NFC.String(t.Subject + " . " + t.Body)
	// Before the numbers to call are taken out: one can stand right behind them.
	saidYears, saidHours := audience.Years(text), hours(text)
	// Neither a day with its hour nor the digits of a code are a number to call.
	rest := wordOrCode.ReplaceAllString(glued.ReplaceAllString(audience.WithoutDays(text), "${1} ${2}${3}"), "#")
	for _, number := range phone.FindAllString(rest, -1) {
		if twoAmounts.MatchString(number) || isRow(number) || strings.Contains(offer.Code, number) {
			continue
		}
		out = append(out, Warning{PhoneInIt, number, fmt.Sprintf("Metinde telefon numarası var: %s", number)})
		text = strings.ReplaceAll(text, number, "#")
	}
	said, offered := audience.OfferValues(audience.Offer{Discount: text}), audience.OfferValues(offer)
	sameHalf := halfIsFifty(text, offer)
	for _, v := range said {
		if !audience.Holds(offered, v) && (v != "%50" || !sameHalf) {
			out = append(out, Warning{NotOffered, v, fmt.Sprintf("Metinde var ama teklifte yok: %s", v)})
		}
	}
	for _, v := range offered {
		// What a code looks like is only guessed in a text, so it is looked for.
		// "500 TL" is not: it would stand in "1.500 TL".
		told := audience.Holds(said, v) || !isAmount(v) && audience.StandsIn(text, v)
		if !told && (v != "%50" || !sameHalf) {
			out = append(out, left(v))
		}
	}
	saidDays, offeredDays := audience.Days(text), audience.Days(offer.Discount+" . "+offer.Ends)
	for _, day := range saidDays {
		if !slices.Contains(offeredDays, day) {
			out = append(out, Warning{NotOffered, audience.Day(day), fmt.Sprintf("Metinde var ama teklifte yok: %s", audience.Day(day))})
		}
	}
	for _, day := range offeredDays {
		if !slices.Contains(saidDays, day) {
			out = append(out, left(audience.Day(day)))
		}
	}
	// A year or an hour that only the text has stays without a word. One of the
	// offer has to be the same, and an hour has to be there.
	offeredYears := audience.Years(offer.Ends)
	for _, day := range audience.Days(offer.Ends) {
		said, offered := saidYears[day], offeredYears[day]
		if len(said) > 0 && len(offered) > 0 && !slices.Contains(said, offered[0]) {
			out = append(out, left(audience.Day(day)+" "+offered[0]))
		}
	}
	for _, hour := range hours(offer.Ends) {
		if !slices.Contains(saidHours, hour) {
			out = append(out, left(hour))
		}
	}
	// What has no value to compare is looked for by its words.
	if offer.Ends != "" && len(audience.Days(offer.Ends)) == 0 && !audience.Mentioned(text, offer.Ends) {
		out = append(out, left(offer.Ends))
	}
	if offer.Discount != "" && !hasNumbers(offer.Discount) && !audience.Mentioned(text, offer.Discount) {
		out = append(out, left(offer.Discount))
	}
	// What stands in a text twice is told once.
	once := []Warning{}
	for _, w := range append(out, promised(text, offer)...) {
		if !slices.Contains(once, w) {
			once = append(once, w)
		}
	}
	return once
}

// isAmount says whether a value of an offer is a percentage or an amount, in the
// form that audience.OfferValues gives them, and no code.
func isAmount(value string) bool {
	return strings.HasPrefix(value, "%") || strings.HasSuffix(value, " TL")
}

func left(value string) Warning {
	return Warning{OfferLeft, value, fmt.Sprintf("Teklifte var ama metinde yok: %s", value)}
}

// MostParts returns the highest number of messages that an SMS of a text is
// charged as, for the people it goes to: names has the name of each, empty for the
// neutral one. Without anybody it is the neutral one that is counted.
func MostParts(t Text, names []string) int {
	if len(names) == 0 {
		names = []string{""}
	}
	most := 0
	for _, name := range names {
		_, body := Render(t, name)
		most = max(most, Parts(body))
	}
	return most
}

// Parts returns how many messages an SMS is charged as. A text that fits the
// basic alphabet of GSM has 160 letters in one part and 153 in each of
// several; any other letter, and ş, ğ and ı are others, makes it 70 and 67.
func Parts(body string) int {
	units, basic := 0, true
	for _, r := range body {
		switch {
		case strings.ContainsRune(gsm, r):
			units++
		case strings.ContainsRune(gsmExtended, r):
			units += 2
		default:
			basic = false
		}
	}
	one, more := 160, 153
	if !basic {
		one, more = 70, 67
		units = 0
		for _, r := range body {
			units += len(string([]rune{r})) / 4 // a letter outside of the first plane counts twice
			units++
		}
	}
	if units <= one {
		return 1
	}
	return (units + more - 1) / more
}

const (
	gsm = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"
	// These take the place of two.
	gsmExtended = "\f^{}\\[~]|€"
)
