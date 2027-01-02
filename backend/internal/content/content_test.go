package content

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rboner/i-SCC/backend/internal/audience"
	"github.com/rboner/i-SCC/backend/internal/broker"
)

func codes(problems []Problem) []string {
	var out []string
	for _, p := range problems {
		out = append(out, p.Code)
	}
	return out
}

func sms(body string) Text { return Text{Channel: broker.SMS, Body: body} }
func mail(subject, body string) Text {
	return Text{Channel: broker.Email, Subject: subject, Body: body}
}

// A message as its customer gets it: the name or the neutral word for it in
// every place of the variable, and what the system adds.
func TestRender(t *testing.T) {
	subject, body := Render(sms("Merhaba {{first_name}}, {{first_name}}!"), " Ayşe ")
	if subject != "" || body != "Merhaba Ayşe, Ayşe!"+OptOut {
		t.Errorf("an SMS: %q, %q", subject, body)
	}
	subject, body = Render(mail("{{first_name}}, size özel", "Merhaba {{first_name}}"), "")
	if subject != Neutral+", size özel" || body != "Merhaba "+Neutral+Store {
		t.Errorf("an e-mail without a name: %q, %q", subject, body)
	}
}

// What stops a text, each with its code, and what looks like it and does not.
func TestWhatStopsAText(t *testing.T) {
	const fine = "Merhaba {{first_name}}, %20 indirim başladı."
	for what, c := range map[string]struct {
		text Text
		want []string
	}{
		"an SMS in order":                     {sms(fine), nil},
		"an e-mail in order":                  {mail("Kış indirimi", fine+"\n\nBekleriz."), nil},
		"nothing":                             {sms(""), []string{Empty}},
		"no subject":                          {mail("", fine), []string{NoSubject}},
		"an SMS with a subject":               {Text{broker.SMS, "Konu", fine}, []string{NeedlessSubj}},
		"a subject of two lines":              {mail("Kış\nindirimi", fine), []string{SubjectBreak}},
		"a subject with a separator of lines": {mail("Kış\u2028indirimi", fine), []string{SubjectBreak}},
		"a NUL":                               {sms("a\x00b"), []string{Unstorable}},
		"bytes that are no letter":            {sms("a\xff"), []string{Unstorable}},
		"another variable":                    {sms("Merhaba {{city}}"), []string{OtherVariable}},
		"a variable with a space":             {sms("Merhaba {{ first_name }}"), []string{OtherVariable}},
		"a variable in capitals":              {sms("Merhaba {{First_Name}}"), []string{OtherVariable}},
		"half a variable":                     {sms("Merhaba {{first_name}"), []string{OtherVariable}},
		"one brace":                           {sms("Merhaba {first_name}"), []string{OtherVariable}},
		"a variable in the subject":           {mail("{{city}} için", fine), []string{OtherVariable}},
		"a tag":                               {mail("Konu", "<b>Merhaba</b>"), []string{Markup}},
		"a tag that is not closed":            {mail("Konu", "Merhaba <img src=x"), []string{Markup}},
		"an entity":                           {mail("Konu", "Merhaba &nbsp;"), []string{Markup}},
		"a comment":                           {mail("Konu", "a <!-- b -->"), []string{Markup}},
		"a link":                              {sms("Tıklayın: https://ornek.com/x"), []string{Link}},
		"a link with www":                     {sms("www.ornek.org adresinde"), []string{Link}},
		"a link without either":               {sms("ornek.com.tr adresinde"), []string{Link}},
		"a name with an ending":               {sms("Hemen ornek.com adresine"), []string{Link}},
		"a name that ends in ı":               {sms("Hemen ayakkabı.com adresine"), []string{Link}},
		"a name that ends in ş":               {sms("alışveriş.com'da"), []string{Link}},
		"www in capitals":                     {sms("(WWW.ORNEK.TR)"), []string{Link}},
		"no space after the point":            {sms("Büyük indirim.Coşkuyla bekliyoruz"), nil},
		"no space, and then Biz":              {sms("İndirim başladı.Biz hazırız"), nil},
		"no space, and then Online":           {sms("İndirim başladı.Online mağazamıza bekleriz"), nil},
		"no space, and then Dev":              {sms("Kış geldi.Dev indirim başladı"), nil},
		"one capital, and a path":             {sms("Magaza.Online/kis adresinde"), []string{Link}},
		"a name that ends in dev":             {sms("ornek.dev adresinde"), []string{Link}},
		"no space, and then Net":              {sms("İndirim başladı.Net fiyatlar"), nil},
		"no space, and then Site":             {sms("İndirim başladı.Site açıldı"), nil},
		"no space, and then Link":             {sms("İndirim başladı.Link aşağıda"), nil},
		"a name in capitals that ends in BIZ": {sms("ORNEK.BIZ adresinde"), []string{Link}},
		// The price of the four above: it could be a name as well.
		"a name with one capital behind the point": {sms("Ornek.Net adresinde"), nil},
		"a name in capitals":                       {sms("ORNEK.NET adresinde"), []string{Link}},
		"a name that ends in online":               {sms("ornek.online adresinde"), []string{Link}},
		"a name that ends in biz":                  {sms("ornek.biz adresinde"), []string{Link}},
		"a short link":                             {sms("bit.ly/abc"), []string{Link}},
		"another scheme":                           {sms("app://open"), []string{Link}},
		"one capital, and a query":                 {sms("Magaza.Online?ref=1 adresinde"), []string{Link}},
		"one capital, and a port":                  {sms("Magaza.Online:8080/kis"), []string{Link}},
		"one capital, and a fragment":              {sms("Magaza.Net#kis"), []string{Link}},
		"no space, and then Online and words":      {sms("İndirim başladı.Online: hemen gelin"), nil},
		"no space, and a question":                 {sms("Hazır mısınız.Biz? Her zaman"), nil},
		"an ending behind the variable":            {sms("Merhaba {{first_name}}.com"), []string{Link}},
		"an ending behind it in the subject":       {mail("{{first_name}}.com.tr", fine), []string{Link}},
		"a scheme behind the variable":             {sms("{{first_name}}://x"), []string{Link}},
		"a tag with the variable":                  {mail("Konu", "Merhaba <{{first_name}}>"), []string{Markup}},
		"an entity with the variable":              {mail("Konu", "Siz&{{first_name}};"), []string{Markup}},
		"a sentence behind the variable":           {sms("Merhaba {{first_name}}.Dev indirim başladı, {{first_name}}."), nil},
		"a sign that is no tag":                    {sms("3 < 5, siz & biz, saat 10:30"), nil},
		"points that are no link":                  {sms("1.500 TL, vb. ürünler, No.5. Son gün 31.12."), nil},
	} {
		if got := codes(Check(c.text, nil)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", what, got, c.want)
		}
		// What somebody gets breaks the same rules as what was written.
		sent := c.text
		sent.Subject, sent.Body = strings.ReplaceAll(sent.Subject, FirstName, "Ayse"), strings.ReplaceAll(sent.Body, FirstName, "Ayse")
		if got := codes(Check(sent, nil)); !slices.Equal(got, c.want) {
			t.Errorf("%s, with a name in it: %q, want %q", what, got, c.want)
		}
	}
}

// A person reads what is wrong in the words of the text, with its variable.
func TestAProblemNamesTheVariable(t *testing.T) {
	problems := Check(sms("Merhaba {{first_name}}.com"), nil)
	if len(problems) != 1 || !strings.HasSuffix(problems[0].Text, ": {{first_name}}.com") {
		t.Errorf("%+v", problems)
	}
}

// The length is that of the whole message, with the line the system adds and
// the name of each recipient, counted in letters and not in bytes.
func TestTheLengthIsMeasuredForEveryRecipient(t *testing.T) {
	// The numbers of the brief, written out: the rest of this test counts
	// with the constants and would not notice other ones.
	if MaxSMS != 160 || MaxSubject != 80 {
		t.Errorf("an SMS has %d letters and a subject %d, want 160 and 80", MaxSMS, MaxSubject)
	}
	room := MaxSMS - utf8.RuneCountInString(OptOut)
	if got := Check(sms(strings.Repeat("ş", room)), nil); len(got) != 0 {
		t.Errorf("160 letters: %+v", got)
	}
	if got := Check(sms(strings.Repeat("ş", room+1)), nil); !slices.Equal(codes(got), []string{TooLong}) {
		t.Errorf("161 letters: %+v", got)
	}
	// Fits "Can" and the neutral greeting, and neither of two longer names.
	text := sms(strings.Repeat("a", room-utf8.RuneCountInString(Neutral)) + FirstName)
	names := []string{"Can", "", "Muhammed Abdurrahman", "Can", "Ayşegül Zübeyde Nur"}
	got := Check(text, names)
	if len(got) != 1 || got[0].Affected != 2 || !strings.HasSuffix(got[0].Example, "Muhammed Abdurrahman"+OptOut) {
		t.Errorf("two of five are too long: %+v", got)
	}
	if got := Check(text, []string{"Can", ""}); len(got) != 0 {
		t.Errorf("without the two: %+v", got)
	}
	// An e-mail is measured by its subject, and its body has a limit of its own.
	if got := Check(mail(strings.Repeat("ş", MaxSubject), "x"), nil); len(got) != 0 {
		t.Errorf("a subject of 80 letters: %+v", got)
	}
	if got := Check(mail(strings.Repeat("ş", MaxSubject+1), "x"), nil); !slices.Equal(codes(got), []string{TooLong}) {
		t.Errorf("a subject of 81 letters: %+v", got)
	}
	if got := Check(mail("x", strings.Repeat("ş", MaxBody+1)), nil); !slices.Equal(codes(got), []string{TooLong}) {
		t.Errorf("a body of 5001 letters: %+v", got)
	}
	if n := Longest([]string{"Can", "Muhammed Abdurrahman"}); n != 20 {
		t.Errorf("the longest name has %d letters, want 20", n)
	}
	if n := Longest(nil); n != utf8.RuneCountInString(Neutral) {
		t.Errorf("without a name the longest is %d letters, want those of the neutral greeting", n)
	}
	if Budget(broker.SMS) != room || Budget(broker.Email) != MaxSubject {
		t.Errorf("the room: %d and %d", Budget(broker.SMS), Budget(broker.Email))
	}
}

// One letter is one letter, however it was typed, and nothing else is
// changed: a Turkish letter is not replaced to save room.
func TestTidy(t *testing.T) {
	got := Tidy(mail(" Kıs\u0327 ", "\r\nbir\r\niki \n"))
	if got.Subject != "Kış" || got.Body != "bir\niki" {
		t.Errorf("%q", got)
	}
}

// A text against its offer, in both directions. Neither stops the text.
func TestCompare(t *testing.T) {
	offer := audience.Offer{Discount: "%20 indirim", Code: "kis-20"}
	for text, want := range map[string][]string{
		"%20 indirim, kod kis-20":             nil,
		"yüzde 20 indirim için KIS-20":        nil,
		"%20 indirim":                         {OfferLeft + " kis-20"},
		"%30 indirim, kod KIS-20":             {NotOffered + " %30", OfferLeft + " %20"},
		"%100 pamuk, %20 indirim, kis-20":     {NotOffered + " %100"},
		"%20 indirim, kis-20. Kodunuz: BAHAR": {NotOffered + " BAHAR"},
		"%20 indirim, kis-20. KODUNUZ BAHAR":  {NotOffered + " BAHAR"},
		"500 TL ve %20 indirim, kod BAHAR50":  {NotOffered + " 500 TL", NotOffered + " BAHAR50", OfferLeft + " kis-20"},
	} {
		var got []string
		for _, w := range Compare(sms(text), offer) {
			got = append(got, w.Code+" "+w.Value)
			if w.Text == "" {
				t.Errorf("%q: a warning without words", text)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if got := Compare(mail("Her siparişe kupa hediye", "%20 indirim, kis-20"), offer); len(got) != 1 || got[0].Value != "hediye" {
		t.Errorf("a gift at the end of a subject: %+v", got)
	}
	if got := Compare(mail("%20 indirim", "Kod: kis-20"), offer); len(got) != 0 {
		t.Errorf("an e-mail with its offer in two places: %+v", got)
	}
}

// What is taken out of a text leaves everything else at its place.
func TestANumberIsTakenOutInPlace(t *testing.T) {
	for text, want := range map[string]string{
		"20 % 10 Ocak'a kadar": "#    10 Ocak'a kadar",
		"10 Ocak % 20 indirim": "10 Ocak #    indirim",
	} {
		if got := audience.WithoutAmounts(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// The last day, an offer without a number, and a number to call.
func TestCompareWhatHasNoValue(t *testing.T) {
	until, free, sunday := audience.Offer{Ends: "10 Ocak"}, audience.Offer{Discount: "ücretsiz kargo"}, audience.Offer{Ends: "pazar günü"}
	for _, c := range []struct {
		text  string
		offer audience.Offer
		want  []string
	}{
		{"Son gün 10 Ocak.", until, nil},
		{"10 OCAK'a kadar", until, nil},
		{"10.01.2027 gününe kadar", until, nil},
		{"10/1 son gün", until, nil},
		{"Son gün 1/2.", audience.Offer{Ends: "1 Şubat"}, nil},
		{"1/2'ye kadar", audience.Offer{}, []string{NotOffered + " 1 Şubat"}},
		{"İkinci ürün 1/2 fiyatına", audience.Offer{}, nil},
		{"Fiyatın 1/2'si bizden, 3/4 oranında", audience.Offer{}, nil},
		{"500 TL indirim", audience.Offer{Discount: "500 TL indirim"}, nil},
		{"1.500 TL indirim sizi bekliyor", audience.Offer{Discount: "500 TL indirim"}, []string{NotOffered + " 1500 TL", OfferLeft + " 500 TL"}},
		{"%20,5 indirim", audience.Offer{Discount: "%20 indirim"}, []string{NotOffered + " %20.5", OfferLeft + " %20"}},
		{"yaz20 ile alın", audience.Offer{Code: "YAZ20"}, nil},
		{"36 38 40 42 44 beden", audience.Offer{}, nil},
		{"36-38-40-42-44 numaralar", audience.Offer{}, nil},
		{"36/38/40/42/44/46", audience.Offer{}, nil},
		{"98-104-110-116 beden", audience.Offer{}, nil},
		{"104-110-116-122 beden", audience.Offer{}, nil},
		{"5-6 7-8 9-10 11-12 yaş", audience.Offer{}, nil},
		// A number to call stays one behind other numbers.
		{"90 532 111 22 33", audience.Offer{}, []string{PhoneInIt + " 90 532 111 22 33"}},
		{"90 0532 111 22 33", audience.Offer{}, []string{PhoneInIt + " 90 0532 111 22 33"}},
		{"7/24 0850 123 45 67 numarasından", audience.Offer{}, []string{PhoneInIt + " 7/24 0850 123 45 67"}},
		{"7/24 444 1 234", audience.Offer{}, []string{PhoneInIt + " 7/24 444 1 234"}},
		{"Bağdat Cad. No: 12 0216 345 67 89", audience.Offer{}, []string{PhoneInIt + " 12 0216 345 67 89"}},
		{"212 345 6789", audience.Offer{}, []string{PhoneInIt + " 212 345 6789"}},
		{"+36 38 40 42 44", audience.Offer{}, []string{PhoneInIt + " +36 38 40 42 44"}},
		// A part of something, and a day in front of words that begin like a price.
		{"İKİNCİ ÜRÜN 1/2 FİYATINA", audience.Offer{}, nil},
		{"Fiyatın 1/3'ü bizden, ücretin 1/4'ü de", audience.Offer{}, nil},
		{"1/2 ücretine", audience.Offer{}, nil},
		{"10/1 fiyatına son gün", audience.Offer{Ends: "10 Ocak"}, nil},
		{"Son gün 5/12 fiyatlar artıyor", audience.Offer{Ends: "5 Aralık"}, nil},
		{"1/2/2027 fiyatına son gün", audience.Offer{Ends: "1 Şubat"}, nil},
		{"Son gün 5/12 ücretsiz kargo", audience.Offer{Discount: "ücretsiz kargo", Ends: "5 Aralık"}, nil},
		{"Son gün: 5/12\nFiyatına KDV dahildir.", audience.Offer{Ends: "5 Aralık"}, nil},
		{"1/3'e kadar, 2/3'te bitiyor", audience.Offer{}, []string{NotOffered + " 1 Mart", NotOffered + " 2 Mart"}},
		{"3/6/9/12 taksit, 6/8/10/12 yaş", audience.Offer{}, nil},
		// A point in front of the kuruş.
		{"%12.5 indirim", audience.Offer{Discount: "%12,5 indirim"}, nil},
		{"99.90 TL", audience.Offer{Discount: "99,90 TL"}, nil},
		{"Sadece 29.10 TL", audience.Offer{Discount: "29,10 TL"}, nil}, // no 29th of October
		{"1.500.50 TL", audience.Offer{Discount: "1.500,50 TL"}, nil},
		{"Son gün 31.12 %20 indirim", audience.Offer{Discount: "%20 indirim"}, []string{NotOffered + " 31 Aralık"}},
		{"%20 indirim, KIS-20. Kodunuz: BAHAR", audience.Offer{Discount: "%20 indirim", Code: "KIS-20"}, []string{NotOffered + " BAHAR"}},
		{"Son gün 10.01 %20 indirim", audience.Offer{Discount: "%20 indirim", Ends: "10 Ocak"}, nil},
		{"Son gün 10.01 ₺500 indirim", audience.Offer{Discount: "500 TL indirim", Ends: "10 Ocak"}, nil},
		{"Son gün 10.01 % 20 indirim", audience.Offer{Discount: "%20 indirim", Ends: "10 Ocak"}, nil},
		{"12.5 % indirim, 7.5 %", audience.Offer{Discount: "%12,5 indirim ve %7,5"}, nil},
		{"Sepette %12.5", audience.Offer{Discount: "%12,5"}, nil},
		{"20% 10.01'e kadar", audience.Offer{Discount: "%20", Ends: "10 Ocak"}, nil},
		{"20 % 10.01'e kadar", audience.Offer{Discount: "%20", Ends: "10 Ocak"}, nil},
		{"20 % 10 Ocak'a kadar", audience.Offer{Discount: "%20", Ends: "10 Ocak"}, nil},
		{"Son gün 10.01 % 20 indirim", audience.Offer{Discount: "%20", Ends: "10 Ocak"}, nil},
		{"20 % 10/1'e kadar", audience.Offer{Discount: "%20", Ends: "10 Ocak"}, nil},
		{"20 % 10.1.2027'ye kadar", audience.Offer{Discount: "%20", Ends: "10 Ocak"}, nil},
		{"12.5 % 10.01'e kadar", audience.Offer{Discount: "%12,5", Ends: "10 Ocak"}, nil},
		{"12,5 % 10.01'e kadar", audience.Offer{Discount: "%12,5", Ends: "10 Ocak"}, nil},
		{"12.5% 10.01'e kadar", audience.Offer{Discount: "%12,5", Ends: "10 Ocak"}, nil},
		{"20\u00a0% 10 Ocak'a kadar", audience.Offer{Discount: "%20", Ends: "10 Ocak"}, nil},
		{"20\u00a0%\u00a010\u00a0Ocak'a kadar", audience.Offer{Discount: "%20", Ends: "10 Ocak"}, nil},
		{"Son gün 31.01 % 20 Ocak indirimi", audience.Offer{Discount: "%20", Ends: "31 Ocak"}, nil},
		{"Son gün 31.01.2027 % 20 Ocak indirimi", audience.Offer{Discount: "%20", Ends: "31 Ocak"}, nil},
		{"Son gün 31/1 % 20 Ocak indirimi", audience.Offer{Discount: "%20", Ends: "31 Ocak"}, nil},
		{"Son gün 10 Ocak 18:00 % 20 Ocak indirimi", audience.Offer{Discount: "%20", Ends: "10 Ocak 18:00"}, nil},
		{"İndirim:20 % 10 Ocak'a kadar", audience.Offer{Discount: "%20", Ends: "10 Ocak"}, nil},
		{"KIS20 % 10 Ocak indirimi", audience.Offer{Discount: "%10", Code: "KIS20"}, nil},
		{"KIS-20 % 10 Ocak indirimi", audience.Offer{Discount: "%10", Code: "KIS-20"}, nil},
		{"Sepette % 12.5", audience.Offer{Discount: "%12,5"}, nil},
		{"% 12.5 indirim", audience.Offer{Discount: "%12,5"}, nil},
		{"Son gün 10.01 %12.5 indirim", audience.Offer{Discount: "%12,5", Ends: "10 Ocak"}, nil},
		{"Bilgi 0212.345.67.89 %20 indirim", audience.Offer{Discount: "%20 indirim"}, []string{PhoneInIt + " 0212.345.67.89"}},
		{"99.90 ₺ 3 taksit", audience.Offer{Discount: "99,90 TL"}, nil},
		{"99.90₺ 3 taksit, 1.500.50 ₺ 5 taksit", audience.Offer{Discount: "99,90 TL ve 1.500,50 TL"}, nil},
		{"149.05 ₺ 3 taksit", audience.Offer{Discount: "149,05 TL"}, nil}, // no day has the number 149
		{"Sadece ₺99.90", audience.Offer{Discount: "99,90 TL"}, nil},
		{"₺199.90 yerine ₺99.90", audience.Offer{Discount: "199,90 TL yerine 99,90 TL"}, nil},
		{"₺1.500 indirim", audience.Offer{Discount: "1500 TL"}, nil},
		{"500 ₺ 10.01'e kadar", audience.Offer{Discount: "500 TL", Ends: "10 Ocak"}, nil},
		{"Son gün 31.12 ₺500 indirim", audience.Offer{Discount: "500 TL indirim", Ends: "31 Aralık"}, nil},
		// A time of day, and the sign belongs to the number behind it.
		{"Son gün 10 Ocak 18.30 ₺500 indirim", audience.Offer{Discount: "500 TL indirim", Ends: "10 Ocak 18:30"}, nil},
		{"Son gün 10 Ocak saat 18.30 ₺500 indirim", audience.Offer{Discount: "500 TL indirim", Ends: "10 Ocak 18:00"}, []string{OfferLeft + " 18:00"}},
		{"18.90₺ 3 taksit", audience.Offer{Discount: "18,90 TL"}, nil},
		{"19.90 ₺ 29.90 ₺ 3 taksit", audience.Offer{Discount: "19,90 TL ve 29,90 TL"}, nil},
		{"1.299.10 ₺ 3 taksit", audience.Offer{Discount: "1.299,10 TL"}, nil},
		{"1.299.10 ₺ 149.05 ₺ 3 taksit", audience.Offer{Discount: "1.299,10 TL ve 149,05 TL"}, nil},
		{"99.90₺", audience.Offer{Discount: "90 TL"}, []string{NotOffered + " 99.9 TL", OfferLeft + " 90 TL"}},
		{"Son gün 20 Ocak.", until, []string{NotOffered + " 20 Ocak", OfferLeft + " 10 Ocak"}},
		{"Stoklarla sınırlı.", until, []string{OfferLeft + " 10 Ocak"}},
		{"1.500 TL ve 3.5 puan", audience.Offer{Discount: "1.500 TL"}, nil},
		{"3 Ağustos'ta görüşelim", audience.Offer{}, []string{NotOffered + " 3 Ağustos"}},
		{"Ücretsiz kargoyla gelir", free, nil},
		{"Kapınıza gelir", free, []string{OfferLeft + " ücretsiz kargo"}},
		{"Pazar gününe kadar", sunday, nil},
		{"Pazartesi gününe kadar", sunday, []string{OfferLeft + " pazar günü"}},
		{"Bizi arayın: 0850 123 45 67", audience.Offer{}, []string{PhoneInIt + " 0850 123 45 67"}},
		{"+90 (532) 111-22-33 ya da 05321112233", audience.Offer{}, []string{PhoneInIt + " +90 (532) 111-22-33", PhoneInIt + " 05321112233"}},
		{"Kodunuz 12345678", audience.Offer{}, nil},
		{"Son gün 10.01.2027 23:59", until, nil},
		{"01.01.2027-10.01.2027 arası", until, []string{NotOffered + " 1 Ocak"}},
		{"01.01-10.01 arası", until, []string{NotOffered + " 1 Ocak"}},
		{"1/1-10/1 arası", until, []string{NotOffered + " 1 Ocak"}},
		{"%20 Ocak indirimi", audience.Offer{Discount: "%20 indirim"}, nil},
		{"7/24 ve 24/7 destek", audience.Offer{}, nil},
		{"Sürüm 10.0123 çıktı", audience.Offer{}, nil},
		{"KIS20 10.01.2027'ye kadar", audience.Offer{Code: "KIS20", Ends: "10 Ocak"}, nil},
		{"KIS20 0850 123 45 67", audience.Offer{Code: "KIS20"}, []string{PhoneInIt + " 0850 123 45 67"}},
		{"Bizi arayın: 444 1 234", audience.Offer{}, []string{PhoneInIt + " 444 1 234"}},
		{"Soru için 4440500 ya da 444 05 00.", audience.Offer{}, []string{PhoneInIt + " 4440500", PhoneInIt + " 444 05 00"}},
		{"0 (532) - 123 45 67", audience.Offer{}, []string{PhoneInIt + " 0 (532) - 123 45 67"}},
		{"12.500 - 15.000 beden, 444.500 adet, 14440500 parça", audience.Offer{}, nil},
		{"31 Aralığa kadar", audience.Offer{Ends: "31 Aralık"}, nil},
		// A number right behind a word, and what only looks like one.
		{"Tel-0850-123-45-67", audience.Offer{}, []string{PhoneInIt + " 0850-123-45-67"}},
		{"WhatsApp-05321112233", audience.Offer{}, []string{PhoneInIt + " 05321112233"}},
		{"tel0850 123 45 67 ya da gsm0532 111 22 33", audience.Offer{}, []string{PhoneInIt + " 0850 123 45 67", PhoneInIt + " 0532 111 22 33"}},
		{"Tel-0850 123 45 67", audience.Offer{}, []string{PhoneInIt + " 0850 123 45 67"}},
		{"Whatsapp905321112233, Tel-444 1 234", audience.Offer{}, []string{PhoneInIt + " 905321112233", PhoneInIt + " 444 1 234"}},
		{"Tel-532 111 22 33, tel-90-850-123-45-67", audience.Offer{}, []string{PhoneInIt + " 532 111 22 33", PhoneInIt + " 90-850-123-45-67"}},
		{"0850 123 45 67, tekrar 0850 123 45 67", audience.Offer{}, []string{PhoneInIt + " 0850 123 45 67"}},
		{"fiyatlar-500 600 700 8, no-505 1200 300", audience.Offer{}, nil},
		{"TEL-0850-123-45-67", audience.Offer{}, []string{NotOffered + " TEL-0850-123-45-67"}},
		{"Kod KIS4442027", audience.Offer{Code: "KIS4442027"}, nil},
		{"Kod kis4442027", audience.Offer{Code: "kis4442027"}, nil},
		{"Kod 1234567890", audience.Offer{Code: "1234567890"}, nil},
		{"Kod KUPON1234567890", audience.Offer{Code: "KUPON1234567890"}, nil},
		{"Kod KIS4442027", audience.Offer{Code: "KIS20"}, []string{NotOffered + " KIS4442027", OfferLeft + " KIS20"}},
		{"Kod TELEFON500 0850 123 45 67", audience.Offer{Code: "TELEFON500"}, []string{PhoneInIt + " 0850 123 45 67"}},
		{"Sipariş-2026123456 yolda, no5 ve no:5, seanslar-10-12-14-16-18", audience.Offer{}, nil},
		{"12.500-15.000 arası beden", audience.Offer{}, nil},
		// Promises without a number.
		{"Ücretsiz kargo", audience.Offer{}, []string{NotOffered + " ücretsiz"}},
		{"ÜCRETSİZ KARGO", audience.Offer{}, []string{NotOffered + " ücretsiz"}},
		{"Ucretsiz kargo", audience.Offer{}, []string{NotOffered + " ucretsiz"}},
		{"Kargo bedava, montaj da ücretsiz", audience.Offer{}, []string{NotOffered + " ücretsiz"}},
		{"YARI FİYATINA", audience.Offer{}, []string{NotOffered + " yarı fiyat"}},
		{"Her siparişe kahve hediye!", audience.Offer{}, []string{NotOffered + " hediye"}},
		{"Hediyeniz hazır", audience.Offer{}, []string{NotOffered + " hediyeniz"}},
		{"%20 indirim ve ücretsiz kargo", audience.Offer{Discount: "%20"}, []string{NotOffered + " ücretsiz"}},
		{"%20 indirim", audience.Offer{Discount: "%20 indirim ve ücretsiz kargo"}, []string{OfferLeft + " ücretsiz"}},
		{"%20 indirim, kargo bizden bedava", audience.Offer{Discount: "%20 indirim ve ücretsiz kargo"}, nil},
		{"Kargo bedava", free, []string{OfferLeft + " ücretsiz kargo"}},
		{"Kargo bizden", audience.Offer{}, []string{NotOffered + " kargo bizden"}},
		{"300 TL ve üzeri kargo bizden", audience.Offer{Discount: "300 TL üzeri ücretsiz kargo"}, nil},
		{"Yarı fiyatına", audience.Offer{Discount: "%50 indirim"}, nil},
		{"%20 indirim, ikinci ürüne %50", audience.Offer{Discount: "%20 indirim, ikinci ürün yarı fiyatına"}, nil},
		{"%50 indirim", audience.Offer{Discount: "yarı fiyat"}, nil},
		{"%50 indirim", audience.Offer{Discount: "yarı fiyat ve ücretsiz kargo"}, []string{OfferLeft + " ücretsiz"}},
		{"Kapınıza gelir", audience.Offer{Discount: "yarı fiyat ve ücretsiz kargo"}, []string{OfferLeft + " ücretsiz", OfferLeft + " yarı fiyat"}},
		{"%60 indirim", audience.Offer{Discount: "yarı fiyat"}, []string{NotOffered + " %60", OfferLeft + " yarı fiyat"}},
		{"Kodunuz: BEDAVA-20", audience.Offer{Code: "BEDAVA-20"}, nil},
		{"Kodunuz: BEDAVA. Montaj da bedava.", audience.Offer{Code: "BEDAVA"}, []string{NotOffered + " bedava"}},
		{"%10 indirim. Kodunuz: ucretsizkargo.", audience.Offer{Discount: "%10 ve ücretsiz kargo", Code: "UCRETSIZKARGO"}, []string{OfferLeft + " ücretsiz"}},
		{"KARGO BEDAVA! Kod: BEDAVA", audience.Offer{Code: "BEDAVA"}, []string{NotOffered + " bedava"}},
		{"KARGO BEDAVA! BEDAVA koduyla", audience.Offer{Code: "BEDAVA"}, []string{NotOffered + " bedava"}},
		{"BEDAVA ile alın", audience.Offer{Code: "BEDAVA"}, nil},
		{"KARGO BEDAVA! BEDAVA ile alın", audience.Offer{Code: "BEDAVA"}, []string{NotOffered + " bedava"}},
		{"KARGO BEDAVA! BEDAVA ile alın", audience.Offer{Discount: "KARGO BEDAVA", Code: "BEDAVA"}, nil},
		// The price: the second one is taken for a promise.
		{"BEDAVA ile alın, BEDAVA ile kazanın", audience.Offer{Code: "BEDAVA"}, []string{NotOffered + " bedava"}},
		// A code is called one before it and behind it, in any case of its letters,
		// and in the offer as well as in the text. Without that it is a word.
		{"%10 indirim, kod BEDAVA", audience.Offer{Discount: "%10 indirim, kod BEDAVA", Code: "BEDAVA"}, nil},
		{"bedava koduyla alın", audience.Offer{Code: "BEDAVA"}, nil},
		{"Kodunuz: ücretsiz", audience.Offer{Code: "ÜCRETSİZ"}, nil},
		{"Kodunuz: bedava", audience.Offer{Code: "BEDAVA"}, nil},
		{"Kargo bedava", audience.Offer{Code: "BEDAVA"}, []string{NotOffered + " bedava"}},
		{"KARGO BEDAVA! Kod: BEDAVA", audience.Offer{Discount: "KARGO BEDAVA", Code: "BEDAVA"}, nil},
		{"%10 indirim. Kodunuz: UCRETSIZKARGO.", audience.Offer{Discount: "%10 ve ücretsiz kargo", Code: "UCRETSIZKARGO"}, []string{OfferLeft + " ücretsiz"}},
		// A gift that is the discount, and one that comes on top of it.
		{"250 TL indirim hediye ediyoruz", audience.Offer{Discount: "250 TL"}, nil},
		{"Teşekkür hediyemiz: 250 TL indirim", audience.Offer{Discount: "250 TL"}, nil},
		{"Teşekkür hediyemiz: 250 TL indirim\n\nBekleriz.", audience.Offer{Discount: "250 TL"}, nil},
		{"Hediyemiz: 250 TL'lik indirim.", audience.Offer{Discount: "250 TL"}, nil},
		{"Hediyeniz: 250 TL. Bekleriz.", audience.Offer{Discount: "250 TL"}, nil},
		{"Hediyemiz: 250 TL, hemen gelin", audience.Offer{Discount: "250 TL"}, nil},
		{"Hediyemiz: 250 TL, kupa", audience.Offer{Discount: "250 TL"}, nil}, // the price of the one above
		{"Teşekkür hediyemiz: 250 TL değerinde kupa", audience.Offer{Discount: "250 TL"}, []string{NotOffered + " hediyemiz"}},
		{"Teşekkür hediyemiz: 250 TL indirim ve kupa", audience.Offer{Discount: "250 TL"}, []string{NotOffered + " hediyemiz"}},
		{"Teşekkür hediyemiz: kupa ve 250 TL indirim", audience.Offer{Discount: "250 TL"}, []string{NotOffered + " hediyemiz"}},
		{"100 TL indirim hediyeniz sizi bekliyor", audience.Offer{Discount: "100 TL"}, nil},
		{"%20 indirim ve kupa hediye", audience.Offer{Discount: "%20"}, []string{NotOffered + " hediye"}},
		{"%20 indirim, kupa hediyemiz de var", audience.Offer{Discount: "%20"}, []string{NotOffered + " hediyemiz"}},
		{"100 TL hediye çeki", audience.Offer{Discount: "100 TL"}, []string{NotOffered + " hediye çeki"}},
		{"%20 indirim", audience.Offer{Discount: "%20 indirim ve kahve hediye"}, []string{OfferLeft + " hediye"}},
		{"14 Şubat hediyemiz sizi bekliyor", audience.Offer{Ends: "14 Şubat"}, []string{NotOffered + " hediyemiz"}},
		{"Tel: 0850 123 45 67 hediyeniz hazır", audience.Offer{}, []string{PhoneInIt + " 0850 123 45 67", NotOffered + " hediyeniz"}},
		{"#hediyeniz hazır", audience.Offer{}, []string{NotOffered + " hediyeniz"}},
		{"KIS20 hediyemiz sizi bekliyor", audience.Offer{Code: "KIS20"}, []string{NotOffered + " hediyemiz"}},
		{"%20 indirim", audience.Offer{Discount: "%20 indirim ve hediye kahve"}, []string{OfferLeft + " hediye"}},
		{"%20 indirim, kahve hediye", audience.Offer{Discount: "%20 indirim ve kahve hediye"}, nil},
		{"Kahve hediye.", audience.Offer{Discount: "hediye kahve"}, []string{OfferLeft + " hediye kahve"}},
		{"3 al 2 öde", audience.Offer{}, []string{NotOffered + " 3 al 2 öde"}},
		{"1 alana 1 bedava", audience.Offer{}, []string{NotOffered + " 1 alana 1 bedava"}},
		{"1 alana 1 bedava", audience.Offer{Discount: "1 alana 1 bedava"}, nil},
		{"3 alana 1 bedava", audience.Offer{Discount: "%10 ve 2 alana 1 bedava"}, []string{OfferLeft + " %10", NotOffered + " 3 alana 1 bedava", OfferLeft + " 2 alana 1 bedava"}},
		{"3 alın 2 ödeyin. 3 AL 2 ÖDE!", audience.Offer{}, []string{NotOffered + " 3 alın 2 ödeyin"}},
		{"3 kitap alın, 2 kitap ödeyin", audience.Offer{Discount: "3 al 2 öde"}, nil},
		{"Kapınıza gelir", audience.Offer{Discount: "3 al 2 öde"}, []string{OfferLeft + " 3 al 2 öde"}},
		{"%10 indirim", audience.Offer{Discount: "%10 indirim ve 3 al 2 öde"}, []string{OfferLeft + " 3 al 2 öde"}},
		{"2 alana 1 bedava", audience.Offer{Discount: "2 al 1 öde"}, []string{NotOffered + " 2 alana 1 bedava", OfferLeft + " 2 al 1 öde"}},
		{"1 alana 1 ürün bedava, 2 alana 3. ürün ücretsiz", audience.Offer{}, []string{NotOffered + " 1 alana 1 ürün bedava", NotOffered + " 2 alana 3. ürün ücretsiz"}},
		{"BİR ALANA BİR HEDİYE", audience.Offer{Discount: "1 alana 1 bedava"}, nil},
		{"3 masal 2 kitap hediye", audience.Offer{Discount: "2 kitap hediye"}, nil},
		{"2 alana 100 TL indirim", audience.Offer{Discount: "100 TL"}, nil},
		// Neither a gift to choose nor a price is a promise.
		{"Sevdiklerinize hediye seçin, hediyelik ürünler geldi", audience.Offer{}, nil},
		{"Yılbaşı hediyenizi seçmek için son günler, annenize en güzel hediye!", audience.Offer{}, nil},
		{"Kargo ücreti 30 TL", audience.Offer{Discount: "30 TL"}, nil},
		{"500 TL'lik alana 50 TL", audience.Offer{Discount: "500 TL'ye 50 TL"}, nil},
		// A part of something is no day, and a row of sizes no number to call.
		{"1/2 porsiyon, 1/2 litre, 1/2 lt, 1/2 kg, 1/2 kilo, 1/2 bedeline, 1/2 ücretine, 1/2 tutarında", audience.Offer{}, nil},
		{"fiyatın 1/2'sini, 1/3'üne, 1/4'ünü ödeyin", audience.Offer{}, nil},
		{"3/6/9/12 taksit", audience.Offer{}, nil},
		{"3/6/12 taksit, 6/12/24 taksit, 6/12/36 taksit", audience.Offer{}, nil},
		{"10/1/27'ye kadar", until, nil},
		{"Son gün 10/1 fiyatına", until, nil},
		{"4 ocaklı set", audience.Offer{}, nil},
		{"3/4 kollu bluzlarda %20 indirim", audience.Offer{Discount: "%20 indirim"}, nil},
		{"3/4 kolay taksit", audience.Offer{}, []string{NotOffered + " 3 Nisan"}},
		{"10 Ocakta bitiyor", until, nil},
		{"212 345 67 89", audience.Offer{}, []string{PhoneInIt + " 212 345 67 89"}},
		{"10.500-15.000 adet stok", audience.Offer{}, nil},
		// The year and the hour of the last day, when the offer names them.
		{"Son gün 10 Ocak 2026.", audience.Offer{Ends: "10 Ocak 2027"}, []string{OfferLeft + " 10 Ocak 2027"}},
		{"Son gün 10.01.2026", audience.Offer{Ends: "10 Ocak 2027"}, []string{OfferLeft + " 10 Ocak 2027"}},
		{"10 Ocak 2028'e kadar", audience.Offer{Ends: "10.01.27"}, []string{OfferLeft + " 10 Ocak 2027"}},
		{"Son gün 10 Ocak.", audience.Offer{Ends: "10 Ocak 2027"}, nil},
		{"10.01.27'ye kadar", audience.Offer{Ends: "10 Ocak 2027"}, nil},
		{"Son gün 10 Ocak 2027.", until, nil},
		{"10 Ocak 2026 ile 10 Ocak 2027 arası", audience.Offer{Ends: "10 Ocak 2027"}, nil},
		{"10 Ocak saat 23:59", audience.Offer{Ends: "10 Ocak saat 18:00"}, []string{OfferLeft + " 18:00"}},
		{"Son gün 10 Ocak", audience.Offer{Ends: "10 Ocak saat 18:00"}, []string{OfferLeft + " 18:00"}},
		{"10 Ocak saat 09.00'a kadar", audience.Offer{Ends: "10 Ocak 9:00"}, nil},
		{"Son gün 10 Ocak", audience.Offer{Ends: "10 Ocak'a kadar"}, nil},
		{"Son gün 10 Ocak/18:00", until, nil},
		{"31.12.2026/23:59'a kadar", audience.Offer{Ends: "31 Aralık"}, nil},
		{"Son gün 10 Ocak saat 18.10'a kadar", audience.Offer{Ends: "10 Ocak 18:10"}, nil},
		{"Saat 10'da başlar, son gün 18.10", audience.Offer{Ends: "18 Ekim"}, nil},
		{"Saat 10.10.2027'de duruyor", audience.Offer{Ends: "10 Ekim"}, nil},
		{"10 Ocak 0:00'a kadar", audience.Offer{Ends: "10 Ocak 00:00"}, nil},
		{"10 Ocak 00:00", audience.Offer{Ends: "10 Ocak 0:00"}, nil},
		// "Saat" is a watch and a count of hours as well.
		{"Son 24 saat 31.12'ye kadar %20 indirim", audience.Offer{Discount: "%20 indirim"}, []string{NotOffered + " 31 Aralık"}},
		{"Akıllı saat 18.10'a kadar %20 indirim", audience.Offer{Discount: "%20 indirim"}, []string{NotOffered + " 18 Ekim"}},
		{"Son 48 saat\n11.12'ye kadar", audience.Offer{Ends: "11 Aralık"}, nil},
		{"Son 24 saat 11.12'ye kadar", audience.Offer{Ends: "11 Aralık"}, nil},
		{"Bugün saat 31.12'ye kadar", audience.Offer{Ends: "31 Aralık"}, nil},
		{"Son gün saat 18.10'a kadar", audience.Offer{Ends: "10 Ocak 18:10"}, []string{OfferLeft + " 10 Ocak"}},
		{"Son gün 10.01.2027 saat 18.10'a kadar", audience.Offer{Ends: "10 Ocak 18:10"}, nil},
		{"Son gün 10.01 saat 18.10'a kadar", audience.Offer{Ends: "10 Ocak 18:10"}, nil},
		{"Son gün 10/1 saat 18.10'a kadar", audience.Offer{Ends: "10 Ocak 18:10"}, nil},
		{"Son gün 10 Ocak Cuma saat 18.10'a kadar", audience.Offer{Ends: "10 Ocak 18:10"}, nil},
		{"SON GÜN 10 OCAK CUMARTESİ SAAT 18.10", audience.Offer{Ends: "10 Ocak 18:10"}, nil},
		{"Pazartesi saat 18.10'a kadar", audience.Offer{}, nil},
		{"Salı saat 18.10'a kadar", audience.Offer{}, nil},
		{"Çarşamba saat 18.10'a kadar", audience.Offer{}, nil},
		{"Perşembe saat 18.10'a kadar", audience.Offer{}, nil},
		{"Pazar saat 18.10'a kadar", audience.Offer{}, nil},
		{"Son gün 10 Ocak, saat 18.10'a kadar", audience.Offer{Ends: "10 Ocak 18:10"}, nil},
		{"Son gün 10 Ocak 2027 saat 18.10'a kadar", audience.Offer{Ends: "10 Ocak 18:10"}, nil},
		{"Kapanış bugün saat\n11.12'ye kadar", audience.Offer{Ends: "11 Aralık"}, nil},
		{"Son gün 5/12 kol saatlerinde %20 indirim", audience.Offer{Discount: "%20 indirim"}, []string{NotOffered + " 5 Aralık"}},
		{"Son gün 3/4 kol saatlerinde %20 indirim", audience.Offer{Discount: "%20 indirim", Ends: "3 Nisan"}, nil},
		// What stands behind "kodla" is no code.
		{"%10 indirim, kod: BEDAVA", audience.Offer{Discount: "%10 indirim ve bu kodla bedava kargo", Code: "BEDAVA"}, []string{OfferLeft + " bedava"}},
		{"%10 indirim, kodunuz: ÜCRETSİZ. Bu kodla ücretsiz kargo!", audience.Offer{Discount: "%10 indirim", Code: "ÜCRETSİZ"}, []string{NotOffered + " ücretsiz"}},
		{"31 Aralık 18:00'e kadar", audience.Offer{Ends: "31 Aralık 24:00"}, []string{OfferLeft + " 24:00"}},
		{"31 Aralık saat 24'e kadar", audience.Offer{Ends: "31 Aralık 24:00"}, nil},
		{"10 Ocak 23:59'a kadar", audience.Offer{Ends: "10 Ocak saat 18'e kadar"}, []string{OfferLeft + " 18:00"}},
		{"10 Ocak 00:30'a kadar", audience.Offer{Ends: "10 Ocak 0:30"}, nil},
		{"10 Ocak saat 18'e kadar", audience.Offer{Ends: "10 Ocak 18:00"}, nil},
		{"10 Ocak, saat 18.", audience.Offer{Ends: "10 Ocak 18:00"}, nil},
		{"10 Ocak saat 18.30'a kadar", audience.Offer{Ends: "10 Ocak saat 18"}, []string{OfferLeft + " 18:00"}},
		// A number to call right behind them takes no year and no hour away.
		{"Son gün 10 Ocak 2026. 0850 123 45 67", audience.Offer{Ends: "10 Ocak 2027"}, []string{PhoneInIt + " 0850 123 45 67", OfferLeft + " 10 Ocak 2027"}},
		{"Son gün 10 Ocak 2026 0850 123 45 67", audience.Offer{Ends: "10 Ocak 2027"}, []string{PhoneInIt + " 2026 0850 123 45 67", OfferLeft + " 10 Ocak 2027"}},
		{"Son gün 10 Ocak 18:00. 0850 123 45 67", audience.Offer{Ends: "10 Ocak 18:00"}, []string{PhoneInIt + " 0850 123 45 67"}},
		{"Son gün 10 Ocak 18:00 0850 123 45 67", audience.Offer{Ends: "10 Ocak 18:00"}, []string{PhoneInIt + " 00 0850 123 45 67"}},
		{"36 38 40 42 44. 3 gün kaldı", audience.Offer{}, nil},
		{"Tel (0850).123.45.67", audience.Offer{}, []string{PhoneInIt + " (0850).123.45.67"}},
		{"10 KASIM'da", audience.Offer{Ends: "10 kasım"}, nil},
	} {
		var got []string
		for _, w := range Compare(sms(c.text), c.offer) {
			got = append(got, w.Code+" "+w.Value)
			if !strings.Contains(w.Text, w.Value) {
				t.Errorf("%q: the words %q do not name %q", c.text, w.Text, w.Value)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
}

// A text that says the offer word for word leaves nothing out and adds
// nothing, whatever the offer is, and in whichever form its letters came.
func TestATextThatIsTheOffer(t *testing.T) {
	for _, offer := range []string{"250 TL hediye", "%20 indirim hediyemiz", "2 ürün alana 100 TL hediye çeki", "100 TL'lik hediye çeki", "3 al 2 öde", "3 al 2 o\u0308de", "2 alana 1 bedava ve ücretsiz kargo", "kahve hediye", "%20 indirim ve kahve hediye", "yarı fiyatına", "ikinci ürün %50 indirimli", "300 TL üzeri kargo bizden", "10 Ocak'a kadar hediye paketi bedava"} {
		if got := Compare(sms(offer), audience.Offer{Discount: offer}); len(got) != 0 {
			t.Errorf("%q: %+v, want no warning", offer, got)
		}
	}
	if got := Compare(sms("3 alın 2 ödeyin"), audience.Offer{Discount: "3 al 2 o\u0308de"}); len(got) != 0 {
		t.Errorf("a letter in two characters: %+v", got)
	}
}

// A name is data of a customer, and no part of a text that was checked.
func TestANameBreaksNoLine(t *testing.T) {
	name := "Eve\r\nBcc: x@example.com\u2028\t son"
	subject, body := Render(mail("{{first_name}}, size özel", "Merhaba {{first_name}}"), name)
	if subject != "Eve Bcc: x@example.com son, size özel" || !strings.HasPrefix(body, "Merhaba Eve Bcc: x@example.com son\n") {
		t.Errorf("%q, %q", subject, body)
	}
	if got := Longest([]string{name}); got != len([]rune("Eve Bcc: x@example.com son")) {
		t.Errorf("the name is counted with %d letters", got)
	}
}

// An SMS is charged by who gets it: one letter outside of the alphabet of GSM
// in a name halves the room.
func TestMostParts(t *testing.T) {
	text := sms(strings.Repeat("a", 100) + " " + FirstName)
	for _, c := range []struct {
		names []string
		want  int
	}{{[]string{"Can"}, 1}, {[]string{"Can", "Şükrü", "Ali"}, 2}, {[]string{"Can", ""}, 3}, {nil, 3}} {
		if got := MostParts(text, c.names); got != c.want {
			t.Errorf("for %q: %d parts, want %d", c.names, got, c.want)
		}
	}
}

// The last day of an offer, and one without a number, are looked for by their
// words. An amount is none of another one, and a code is found as it is written.
func TestCompareTheRestOfTheOffer(t *testing.T) {
	until, free := audience.Offer{Ends: "31 Aralık"}, audience.Offer{Discount: "ücretsiz kargo"}
	for _, c := range []struct {
		text  string
		offer audience.Offer
		want  []string
	}{
		{"Son gün 31 Aralık.", until, nil},
		{"31 ARALIK'a kadar", until, nil},
		{"31 aralığa kadar", until, nil},
		{"Son gün 15 Ocak.", until, []string{NotOffered + " 15 Ocak", OfferLeft + " 31 Aralık"}},
		{"Stoklarla sınırlı.", until, []string{OfferLeft + " 31 Aralık"}},
		{"Pazartesi gününe kadar", audience.Offer{Ends: "pazar günü"}, []string{OfferLeft + " pazar günü"}},
		{"Ücretsiz kargoyla gelir", free, nil},
		{"Kapınıza gelir", free, []string{OfferLeft + " ücretsiz kargo"}},
		{"%20 kaçmaz", audience.Offer{Discount: "%20 indirim"}, nil},
		// Next to a number the words that promise something are looked for.
		{"%20 indirim sizi bekliyor", audience.Offer{Discount: "%20 indirim ve ücretsiz kargo"}, []string{OfferLeft + " ücretsiz"}},
		{"%20 indirim, kargo da bedava", audience.Offer{Discount: "%20 indirim ve ücretsiz kargo"}, nil},
		{"500 TL üzeri ücretsiz kargo", audience.Offer{Discount: "500 TL üzeri ücretsiz kargo"}, nil},
		{"100 TL indirim", audience.Offer{Discount: "100 TL indirim ve kahve hediye"}, []string{OfferLeft + " hediye"}},
		{"Merhaba", audience.Offer{Discount: " ", Ends: " "}, nil},
		{"100 TL indirim, hediyeniz hazır", audience.Offer{Discount: "100 TL indirim ve kahve hediye"}, nil},
		{"1.500 TL indirim sizi bekliyor", audience.Offer{Discount: "500 TL indirim"}, []string{NotOffered + " 1500 TL", OfferLeft + " 500 TL"}},
		{"500 TL indirim", audience.Offer{Discount: "500 TL indirim"}, nil},
		{"%20,5 indirim", audience.Offer{Discount: "%20 indirim"}, []string{NotOffered + " %20.5", OfferLeft + " %20"}},
		{"yaz20 ile alın", audience.Offer{Code: "YAZ20"}, nil},
	} {
		var got []string
		for _, w := range Compare(sms(c.text), c.offer) {
			got = append(got, w.Code+" "+w.Value)
			if !strings.Contains(w.Text, w.Value) {
				t.Errorf("%q: the words %q do not name %q", c.text, w.Text, w.Value)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
}

// How many parts an SMS is charged as. One Turkish letter that is not in the
// alphabet of GSM is enough to halve the room.
func TestParts(t *testing.T) {
	for _, c := range []struct {
		body string
		want int
	}{
		{"", 1}, {strings.Repeat("a", 160), 1}, {strings.Repeat("a", 161), 2}, {strings.Repeat("a", 306), 2}, {strings.Repeat("a", 307), 3},
		{strings.Repeat("ü", 160), 1}, {strings.Repeat("ş", 70), 1}, {strings.Repeat("ş", 71), 2}, {strings.Repeat("a", 134) + "ş", 3},
		{strings.Repeat("€", 80), 1}, {strings.Repeat("€", 81), 2}, {strings.Repeat("😀", 35), 1}, {strings.Repeat("😀", 36), 2},
	} {
		if got := Parts(c.body); got != c.want {
			t.Errorf("%d letters of %.4q: %d parts, want %d", utf8.RuneCountInString(c.body), c.body, got, c.want)
		}
	}
}

// What cannot be stored is taken out, and nothing else is.
func TestStorable(t *testing.T) {
	if got := Storable("a\x00ş\x1b\xff\n\tb "); got != "aş\n\tb " {
		t.Errorf("%q", got)
	}
}

// The line that ends an SMS costs no letter more than it has: a message
// without a Turkish letter of its own is one part.
func TestTheOptOutLineIsCheap(t *testing.T) {
	_, body := Render(sms("Merhaba {{first_name}}, "+strings.Repeat("a", 100)), "Can")
	if n := Parts(body); n != 1 {
		t.Errorf("%d parts, want one: %q", n, body)
	}
}
