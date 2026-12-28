package loadtest

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Fake data template functions, drawn from the sender's random source (so
// --seed repeats them per worker):
//
//	{{fake "email"}}        one plausible value of a kind (fakeKinds)
//	{{randAlpha 8}}         letters
//	{{randHex 16}}          lowercase hexadecimal digits
//	{{randFloat 1.5 9.5}}   a float from lo up to, not including, hi
//
// They are what Postman's {{$randomEmail}}, {{$randomFirstName}} ... and
// the JetBrains HTTP client's {{$random.email}}, {{$random.hexadecimal(8)}}
// ... import as. The word lists are small and made up: nothing here is a
// real person's data. Emails, URLs and domains are under example.com,
// example.org and example.net (RFC 2606), IP addresses in the
// documentation ranges (RFC 5737, RFC 3849), phone numbers 555-01xx.
//
// Each kind appends to a buffer, so a call costs one string allocation.

type fakeFn func(r *rand.Rand, b []byte) []byte

// fakeKinds is every kind {{fake KIND}} knows. Read only.
var fakeKinds = map[string]fakeFn{
	// text, numbers, colors
	"boolean":      list(fakeBools),
	"color":        list(fakeColors),
	"hexColor":     fakeHexColor,
	"abbreviation": list(fakeAbbreviations),
	// internet
	"ipv4":      fakeIPv4,
	"ipv6":      fakeIPv6,
	"mac":       fakeMAC,
	"password":  func(r *rand.Rand, b []byte) []byte { return appendRand(r, b, randAlphabet, 15) },
	"locale":    list(fakeLocales),
	"userAgent": list(fakeUserAgents),
	"protocol":  list([]string{"http", "https"}),
	"semver":    fakeSemver,
	// names
	"firstName":  list(fakeFirstNames),
	"lastName":   list(fakeLastNames),
	"fullName":   join(" ", list(fakeFirstNames), list(fakeLastNames)),
	"namePrefix": list(fakeNamePrefixes),
	"nameSuffix": list(fakeNameSuffixes),
	"userName":   fakeUserName,
	// jobs
	"jobArea":       list(fakeJobAreas),
	"jobDescriptor": list(fakeJobDescriptors),
	"jobType":       list(fakeJobTypes),
	"jobTitle":      join(" ", list(fakeJobDescriptors), list(fakeJobAreas), list(fakeJobTypes)),
	// phone, address, location
	"phone":         fakePhone,
	"phoneExt":      fakePhoneExt,
	"city":          fakeCity,
	"streetName":    fakeStreetName,
	"streetAddress": fakeStreetAddress,
	"fullAddress":   fakeFullAddress,
	"zipCode":       digits(5),
	"state":         list(fakeStates),
	"country":       list(fakeCountries),
	"countryCode":   list(fakeCountryCodes),
	"latitude":      func(r *rand.Rand, b []byte) []byte { return appendFixed(b, r.Float64()*180-90, 4) },
	"longitude":     func(r *rand.Rand, b []byte) []byte { return appendFixed(b, r.Float64()*360-180, 4) },
	// images
	"avatarUrl": func(r *rand.Rand, b []byte) []byte {
		return strconv.AppendInt(append(b, "https://avatars.example.com/u/"...), int64(r.IntN(9_000_000)+1_000_000), 10)
	},
	"imageUrl": func(r *rand.Rand, b []byte) []byte {
		b = append(b, "https://images.example.com/640/480/"...)
		return append(b, fakeImageTopics[r.IntN(len(fakeImageTopics))]...)
	},
	"imageDataUri": fakeImageDataURI,
	// finance
	"bankAccount":     digits(8),
	"bankAccountName": list(fakeAccountNames),
	"creditCardMask":  digits(4),
	"bic":             fakeBIC,
	"iban":            fakeIBAN,
	"transactionType": list([]string{"deposit", "withdrawal", "payment", "invoice"}),
	"currencyCode":    list(fakeCurrencyCodes),
	"currencyName":    list(fakeCurrencyNames),
	"currencySymbol":  list([]string{"$", "€", "£", "¥", "₹", "₩", "Fr", "kr"}),
	"bitcoin":         fakeBitcoin,
	// business
	"company":               fakeCompany,
	"companySuffix":         list(fakeCompanySuffixes),
	"bs":                    join(" ", list(fakeBsBuzz), list(fakeBsAdjectives), list(fakeBsNouns)),
	"bsAdjective":           list(fakeBsAdjectives),
	"bsBuzz":                list(fakeBsBuzz),
	"bsNoun":                list(fakeBsNouns),
	"catchPhrase":           join(" ", list(fakeCatchAdjectives), list(fakeCatchDescriptors), list(fakeCatchNouns)),
	"catchPhraseAdjective":  list(fakeCatchAdjectives),
	"catchPhraseDescriptor": list(fakeCatchDescriptors),
	"catchPhraseNoun":       list(fakeCatchNouns),
	// databases
	"dbColumn":    list([]string{"id", "title", "name", "email", "status", "group", "token", "category", "password", "comment", "avatar", "createdAt", "updatedAt"}),
	"dbType":      list([]string{"int", "varchar", "text", "date", "datetime", "tinyint", "time", "timestamp", "smallint", "mediumint", "bigint", "decimal", "float", "double", "real", "bit", "boolean", "serial", "blob", "binary", "enum", "set", "geometry", "point"}),
	"dbCollation": list([]string{"utf8_unicode_ci", "utf8_general_ci", "utf8_bin", "ascii_bin", "ascii_general_ci", "cp1250_bin", "cp1250_general_ci"}),
	"dbEngine":    list([]string{"InnoDB", "MyISAM", "MEMORY", "CSV", "BLACKHOLE", "ARCHIVE"}),
	// dates (RFC 3339, UTC)
	"dateFuture": func(r *rand.Rand, b []byte) []byte { return fakeDate(r, b, 1, 365*24*time.Hour) },
	"datePast":   func(r *rand.Rand, b []byte) []byte { return fakeDate(r, b, -1, 365*24*time.Hour) },
	"dateRecent": func(r *rand.Rand, b []byte) []byte { return fakeDate(r, b, -1, 24*time.Hour) },
	"weekday":    list([]string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}),
	"month":      list([]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}),
	// domains, emails, user names
	"domain":       fakeDomain,
	"domainSuffix": list([]string{"com", "org", "net", "io", "info", "biz"}),
	"domainWord":   list(fakeDomainWords),
	"email":        fakeEmail,
	"url":          func(r *rand.Rand, b []byte) []byte { return fakeDomain(r, append(b, "https://"...)) },
	// files
	"fileName":       fakeFileName(fakeFileExts),
	"fileType":       list([]string{"application", "audio", "font", "image", "model", "text", "video"}),
	"fileExt":        list(fakeFileExts),
	"commonFileName": fakeFileName(fakeCommonFileExts),
	"commonFileType": list([]string{"application", "audio", "image", "text", "video"}),
	"commonFileExt":  list(fakeCommonFileExts),
	"filePath": func(r *rand.Rand, b []byte) []byte {
		b = append(b, fakeDirs[r.IntN(len(fakeDirs))]...)
		return fakeFileName(fakeFileExts)(r, append(b, '/'))
	},
	"dirPath":  list(fakeDirs),
	"mimeType": list([]string{"application/json", "application/pdf", "application/xml", "application/zip", "audio/mpeg", "audio/wav", "image/gif", "image/jpeg", "image/png", "image/svg+xml", "text/csv", "text/html", "text/plain", "video/mp4", "video/webm"}),
	// stores
	"price": func(r *rand.Rand, b []byte) []byte {
		return appendFixed(b, float64(r.IntN(99_900)+100)/100, 2) // 1.00 to 999.99
	},
	"product":          list(fakeProducts),
	"productAdjective": list(fakeProductAdjectives),
	"productMaterial":  list(fakeProductMaterials),
	"productName":      join(" ", list(fakeProductAdjectives), list(fakeProductMaterials), list(fakeProducts)),
	"department":       list(fakeDepartments),
	// grammar
	"noun":      list(fakeNouns),
	"verb":      list(fakeVerbs),
	"ingVerb":   list(fakeIngVerbs),
	"adjective": list(fakeAdjectives),
	"word":      list(fakeAllWords),
	"words":     func(r *rand.Rand, b []byte) []byte { return appendWords(r, b, fakeAllWords, 2+r.IntN(2), " ") },
	"phrase":    fakePhrase,
	// lorem ipsum, each on one line (no line breaks, so it can stand in a
	// JSON string)
	"loremWord":       list(fakeLorem),
	"loremWords":      func(r *rand.Rand, b []byte) []byte { return appendWords(r, b, fakeLorem, 3, " ") },
	"loremSentence":   loremSentence,
	"loremSentences":  loremN(2, 5, loremSentence),
	"loremParagraph":  loremN(3, 5, loremSentence),
	"loremParagraphs": loremN(3, 3, loremN(3, 5, loremSentence)),
	"loremText":       loremN(1, 3, loremSentence),
	"loremLines":      loremN(1, 4, loremSentence),
	"loremSlug":       func(r *rand.Rand, b []byte) []byte { return appendWords(r, b, fakeLorem, 3, "-") },
}

// FakeKinds lists the kinds {{fake KIND}} knows, sorted.
func FakeKinds() []string {
	out := make([]string, 0, len(fakeKinds))
	for k := range fakeKinds {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// fake is {{fake KIND}}.
func fake(r *rand.Rand, kind string) (string, error) {
	fn, ok := fakeKinds[kind]
	if !ok {
		return "", fakeKindError(kind)
	}
	var buf [96]byte
	return string(fn(r, buf[:0])), nil
}

func fakeKindError(kind string) error {
	if s := closestKind(kind); s != "" {
		return fmt.Errorf("fake has no kind %q (did you mean %q?); see the templates in docs/guide/config.md", kind, s)
	}
	return fmt.Errorf("fake has no kind %q; see the templates in docs/guide/config.md", kind)
}

// closestKind is the kind nearest to kind (case ignored, at most 2 edits
// away), or "".
func closestKind(kind string) string {
	best, bestD := "", 3
	lk := strings.ToLower(kind)
	for _, k := range FakeKinds() {
		if d := editDistance(lk, strings.ToLower(k)); d < bestD {
			best, bestD = k, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// randAlpha is n letters ({{randAlpha 8}}), at most 4096.
func randAlpha(r *rand.Rand, n int) string {
	return string(appendRand(r, nil, randAlphabet[:52], min(max(n, 0), maxRandString)))
}

// randHex is n lowercase hexadecimal digits ({{randHex 16}}), at most 4096.
func randHex(r *rand.Rand, n int) string {
	return string(appendRand(r, nil, "0123456789abcdef", min(max(n, 0), maxRandString)))
}

// randFloat is a float in [lo, hi) ({{randFloat 1.5 9.5}}); lo when
// hi <= lo. Arguments may be written as integers ({{randFloat 0 1000}}).
func randFloat(r *rand.Rand, lo, hi any) (float64, error) {
	l, err := toFloat(lo)
	if err != nil {
		return 0, err
	}
	h, err := toFloat(hi)
	if err != nil {
		return 0, err
	}
	if h <= l {
		return l, nil
	}
	return l + r.Float64()*(h-l), nil
}

func toFloat(v any) (float64, error) {
	switch n := v.(type) {
	case float64:
		return n, nil
	case int:
		return float64(n), nil
	case int64:
		return float64(n), nil
	case string:
		return strconv.ParseFloat(n, 64)
	}
	return 0, fmt.Errorf("randFloat wants numbers, got %v", v)
}

// helpers

func list(l []string) fakeFn {
	return func(r *rand.Rand, b []byte) []byte { return append(b, l[r.IntN(len(l))]...) }
}

func join(sep string, fns ...fakeFn) fakeFn {
	return func(r *rand.Rand, b []byte) []byte {
		for i, fn := range fns {
			if i > 0 {
				b = append(b, sep...)
			}
			b = fn(r, b)
		}
		return b
	}
}

func digits(n int) fakeFn {
	return func(r *rand.Rand, b []byte) []byte { return appendRand(r, b, "0123456789", n) }
}

func appendRand(r *rand.Rand, b []byte, alphabet string, n int) []byte {
	for range n {
		b = append(b, alphabet[r.IntN(len(alphabet))])
	}
	return b
}

func appendFixed(b []byte, f float64, prec int) []byte {
	return strconv.AppendFloat(b, f, 'f', prec, 64)
}

func appendWords(r *rand.Rand, b []byte, words []string, n int, sep string) []byte {
	for i := range n {
		if i > 0 {
			b = append(b, sep...)
		}
		b = append(b, words[r.IntN(len(words))]...)
	}
	return b
}

func appendHexByte(b []byte, v byte) []byte {
	const hexd = "0123456789abcdef"
	return append(b, hexd[v>>4], hexd[v&0xf])
}

func fakeHexColor(r *rand.Rand, b []byte) []byte {
	b = append(b, '#')
	for range 3 {
		b = appendHexByte(b, byte(r.IntN(256)))
	}
	return b
}

// fakeIPv4 is an address in a documentation range (RFC 5737).
func fakeIPv4(r *rand.Rand, b []byte) []byte {
	b = append(b, [...]string{"192.0.2.", "198.51.100.", "203.0.113."}[r.IntN(3)]...)
	return strconv.AppendInt(b, int64(r.IntN(254)+1), 10)
}

// fakeIPv6 is an address in the documentation prefix 2001:db8::/32
// (RFC 3849).
func fakeIPv6(r *rand.Rand, b []byte) []byte {
	b = append(b, "2001:db8"...)
	for range 6 {
		b = strconv.AppendUint(append(b, ':'), uint64(r.IntN(0x10000)), 16)
	}
	return b
}

// fakeMAC is a locally administered unicast address (02:...).
func fakeMAC(r *rand.Rand, b []byte) []byte {
	b = append(b, "02"...)
	for range 5 {
		b = appendHexByte(append(b, ':'), byte(r.IntN(256)))
	}
	return b
}

func fakeSemver(r *rand.Rand, b []byte) []byte {
	b = strconv.AppendInt(b, int64(r.IntN(10)), 10)
	b = strconv.AppendInt(append(b, '.'), int64(r.IntN(20)), 10)
	return strconv.AppendInt(append(b, '.'), int64(r.IntN(20)), 10)
}

func fakeUserName(r *rand.Rand, b []byte) []byte {
	b = append(b, fakeFirstNames[r.IntN(len(fakeFirstNames))]...)
	b = append(append(b, '.'), fakeLastNames[r.IntN(len(fakeLastNames))]...)
	return strconv.AppendInt(b, int64(r.IntN(100)), 10)
}

func fakeEmail(r *rand.Rand, b []byte) []byte {
	start := len(b)
	b = append(b, fakeFirstNames[r.IntN(len(fakeFirstNames))]...)
	b = append(append(b, '.'), fakeLastNames[r.IntN(len(fakeLastNames))]...)
	for i := start; i < len(b); i++ {
		if c := b[i]; c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	b = strconv.AppendInt(b, int64(r.IntN(100)), 10)
	return append(b, [...]string{"@example.com", "@example.org", "@example.net"}[r.IntN(3)]...)
}

// fakeDomain is a host under example.com, example.org or example.net.
func fakeDomain(r *rand.Rand, b []byte) []byte {
	b = append(b, fakeDomainWords[r.IntN(len(fakeDomainWords))]...)
	return append(b, [...]string{".example.com", ".example.org", ".example.net"}[r.IntN(3)]...)
}

// fakePhone is a 555-01xx number, the range set aside for fiction.
func fakePhone(r *rand.Rand, b []byte) []byte {
	b = append(b, "555-555-01"...)
	return append(b, byte('0'+r.IntN(10)), byte('0'+r.IntN(10)))
}

func fakePhoneExt(r *rand.Rand, b []byte) []byte {
	b = append(fakePhone(r, b), " x"...)
	return strconv.AppendInt(b, int64(r.IntN(900)+100), 10)
}

func fakeCity(r *rand.Rand, b []byte) []byte {
	b = append(b, fakeCityRoots[r.IntN(len(fakeCityRoots))]...)
	return append(b, fakeCitySuffixes[r.IntN(len(fakeCitySuffixes))]...)
}

func fakeStreetName(r *rand.Rand, b []byte) []byte {
	b = append(b, fakeCityRoots[r.IntN(len(fakeCityRoots))]...)
	return append(append(b, ' '), fakeStreetSuffixes[r.IntN(len(fakeStreetSuffixes))]...)
}

func fakeStreetAddress(r *rand.Rand, b []byte) []byte {
	b = strconv.AppendInt(b, int64(r.IntN(9999)+1), 10)
	return fakeStreetName(r, append(b, ' '))
}

func fakeFullAddress(r *rand.Rand, b []byte) []byte {
	b = append(fakeStreetAddress(r, b), ", "...)
	b = append(fakeCity(r, b), ", "...)
	b = append(append(b, fakeStates[r.IntN(len(fakeStates))]...), ' ')
	return appendRand(r, b, "0123456789", 5)
}

func fakeImageDataURI(r *rand.Rand, b []byte) []byte {
	b = append(b, "data:image/svg+xml;charset=UTF-8,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%20width%3D%2264%22%20height%3D%2264%22%3E%3Crect%20width%3D%2264%22%20height%3D%2264%22%20fill%3D%22%23"...)
	for range 3 {
		b = appendHexByte(b, byte(r.IntN(256)))
	}
	return append(b, "%22%2F%3E%3C%2Fsvg%3E"...)
}

const upperAlpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

func fakeBIC(r *rand.Rand, b []byte) []byte {
	b = appendRand(r, b, upperAlpha, 4)
	b = append(b, fakeCountryCodes[r.IntN(len(fakeCountryCodes))]...)
	return appendRand(r, b, upperAlpha+"0123456789", 2)
}

// fakeIBAN is a GB-shaped IBAN with valid check digits (ISO 13616), so an
// API that checks them accepts it: GBkk BBBB SSSSSS AAAAAAAA.
func fakeIBAN(r *rand.Rand, b []byte) []byte {
	var bban [18]byte
	appendRand(r, bban[:0], upperAlpha, 4)
	appendRand(r, bban[4:4], "0123456789", 14)
	// mod 97 of BBAN + "GB00", letters as 10..35
	m := 0
	add := func(c byte) {
		if c >= 'A' && c <= 'Z' {
			v := int(c-'A') + 10
			m = (m*100 + v) % 97
			return
		}
		m = (m*10 + int(c-'0')) % 97
	}
	for _, c := range bban {
		add(c)
	}
	for _, c := range []byte("GB00") {
		add(c)
	}
	check := 98 - m
	b = append(b, 'G', 'B', byte('0'+check/10), byte('0'+check%10))
	return append(b, bban[:]...)
}

func fakeBitcoin(r *rand.Rand, b []byte) []byte {
	const base58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	b = append(b, "13"[r.IntN(2)])
	return appendRand(r, b, base58, 25+r.IntN(9))
}

func fakeCompany(r *rand.Rand, b []byte) []byte {
	b = append(b, fakeLastNames[r.IntN(len(fakeLastNames))]...)
	if r.IntN(3) == 0 {
		b = append(append(b, " and "...), fakeLastNames[r.IntN(len(fakeLastNames))]...)
		return b
	}
	return append(append(b, ' '), fakeCompanySuffixes[r.IntN(len(fakeCompanySuffixes))]...)
}

func fakeDate(r *rand.Rand, b []byte, sign int, span time.Duration) []byte {
	off := time.Duration(r.Int64N(int64(span/time.Second))+1) * time.Second
	if sign < 0 {
		off = -off
	}
	return timeNow().UTC().Add(off).Truncate(time.Second).AppendFormat(b, time.RFC3339)
}

func fakeFileName(exts []string) fakeFn {
	return func(r *rand.Rand, b []byte) []byte {
		b = append(b, fakeNouns[r.IntN(len(fakeNouns))]...)
		b = append(append(b, '_'), fakeProducts[r.IntN(len(fakeProducts))]...)
		for i := len(b) - 1; i >= 0 && b[i] != '_'; i-- {
			if c := b[i]; c >= 'A' && c <= 'Z' {
				b[i] = c + 'a' - 'A'
			}
		}
		return append(append(b, '.'), exts[r.IntN(len(exts))]...)
	}
}

func fakePhrase(r *rand.Rand, b []byte) []byte {
	b = append(b, "You can't "...)
	b = append(append(b, fakeVerbs[r.IntN(len(fakeVerbs))]...), " the "...)
	b = append(append(b, fakeAdjectives[r.IntN(len(fakeAdjectives))]...), ' ')
	b = append(append(b, fakeNouns[r.IntN(len(fakeNouns))]...), " without "...)
	b = append(append(b, fakeIngVerbs[r.IntN(len(fakeIngVerbs))]...), " the "...)
	return append(append(b, fakeNouns[r.IntN(len(fakeNouns))]...), '!')
}

func loremSentence(r *rand.Rand, b []byte) []byte {
	start := len(b)
	b = appendWords(r, b, fakeLorem, 4+r.IntN(6), " ")
	if c := b[start]; c >= 'a' && c <= 'z' {
		b[start] = c - 'a' + 'A'
	}
	return append(b, '.')
}

func loremN(lo, hi int, fn fakeFn) fakeFn {
	return func(r *rand.Rand, b []byte) []byte {
		n := lo + r.IntN(hi-lo+1)
		for i := range n {
			if i > 0 {
				b = append(b, ' ')
			}
			b = fn(r, b)
		}
		return b
	}
}

// word lists: short, made up or generic; no real people.

var (
	fakeBools         = []string{"true", "false"}
	fakeColors        = []string{"red", "orange", "yellow", "green", "teal", "blue", "indigo", "violet", "purple", "magenta", "pink", "brown", "black", "white", "gray", "silver", "gold", "olive", "navy", "maroon", "cyan", "lime", "fuchsia", "plum", "orchid", "salmon", "tan", "turquoise"}
	fakeAbbreviations = []string{"API", "CSS", "HTML", "HTTP", "JSON", "SQL", "TCP", "UDP", "XML", "RSS", "SMTP", "SSL", "TLS", "AI", "GB", "PCI", "SAS", "EXE", "FTP", "ADP", "COM", "JBOD", "IB", "SCSI", "SDD", "THX"}
	fakeLocales       = []string{"en", "de", "fr", "es", "it", "pt", "nl", "sv", "da", "nb", "fi", "pl", "cs", "ru", "uk", "tr", "ar", "he", "hi", "ja", "ko", "zh", "id", "vi", "th"}
	fakeUserAgents    = []string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 14_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0",
	}
	fakeFirstNames        = []string{"Ada", "Alex", "Amara", "Ben", "Carla", "Chen", "Dana", "Diego", "Elif", "Ethan", "Fatima", "Grace", "Hana", "Ivan", "Jamal", "Jonas", "Kai", "Lena", "Leo", "Maya", "Mia", "Noah", "Nora", "Omar", "Priya", "Quinn", "Rosa", "Sam", "Sofia", "Tariq", "Uma", "Vera", "Wes", "Yara", "Zoe"}
	fakeLastNames         = []string{"Abbott", "Baker", "Castillo", "Dalton", "Ellis", "Fischer", "Garcia", "Hughes", "Ibrahim", "Jensen", "Kowalski", "Larsen", "Moreno", "Nakamura", "Okafor", "Patel", "Quintero", "Reyes", "Schneider", "Tanaka", "Underwood", "Vargas", "Walsh", "Xu", "Yilmaz", "Zimmer"}
	fakeNamePrefixes      = []string{"Mr.", "Mrs.", "Ms.", "Miss", "Dr.", "Prof."}
	fakeNameSuffixes      = []string{"Jr.", "Sr.", "I", "II", "III", "IV", "V", "MD", "DDS", "PhD", "DVM"}
	fakeJobAreas          = []string{"Accounts", "Applications", "Branding", "Communications", "Configuration", "Creative", "Data", "Factors", "Functionality", "Group", "Identity", "Implementation", "Infrastructure", "Integration", "Interactions", "Marketing", "Metrics", "Mobility", "Operations", "Optimization", "Program", "Quality", "Research", "Response", "Security", "Solutions", "Tactics", "Usability", "Web"}
	fakeJobDescriptors    = []string{"Lead", "Senior", "Direct", "Corporate", "Dynamic", "Future", "Product", "National", "Regional", "District", "Central", "Global", "Customer", "Investor", "Principal", "Internal", "International", "Chief"}
	fakeJobTypes          = []string{"Supervisor", "Associate", "Executive", "Liaison", "Officer", "Manager", "Engineer", "Specialist", "Director", "Coordinator", "Administrator", "Architect", "Analyst", "Designer", "Planner", "Orchestrator", "Technician", "Developer", "Producer", "Consultant", "Assistant", "Facilitator", "Agent", "Representative", "Strategist"}
	fakeCityRoots         = []string{"Ash", "Birch", "Cedar", "Clear", "Elm", "Fair", "Fern", "Glen", "Green", "Haw", "Holly", "Lake", "Maple", "Mill", "North", "Oak", "Pine", "River", "Rose", "Silver", "Spring", "Stone", "West", "Willow", "Wood"}
	fakeCitySuffixes      = []string{"ville", "ton", "field", "burgh", "ford", "port", "dale", "haven", "mouth", "bury", "side", "view"}
	fakeStreetSuffixes    = []string{"Street", "Avenue", "Road", "Lane", "Drive", "Court", "Place", "Way", "Boulevard", "Terrace", "Springs", "Square"}
	fakeStates            = []string{"Alabama", "Alaska", "Arizona", "California", "Colorado", "Florida", "Georgia", "Idaho", "Illinois", "Iowa", "Kansas", "Maine", "Michigan", "Montana", "Nevada", "New York", "Ohio", "Oregon", "Texas", "Utah", "Vermont", "Virginia", "Washington", "Wisconsin"}
	fakeCountries         = []string{"Argentina", "Australia", "Austria", "Belgium", "Brazil", "Canada", "Chile", "Denmark", "Egypt", "Finland", "France", "Germany", "Ghana", "Greece", "India", "Indonesia", "Ireland", "Italy", "Japan", "Kenya", "Mexico", "Morocco", "Netherlands", "New Zealand", "Nigeria", "Norway", "Peru", "Poland", "Portugal", "South Korea", "Spain", "Sweden", "Switzerland", "Turkey", "Vietnam"}
	fakeCountryCodes      = []string{"AR", "AU", "AT", "BE", "BR", "CA", "CL", "DK", "EG", "FI", "FR", "DE", "GH", "GR", "IN", "ID", "IE", "IT", "JP", "KE", "MX", "MA", "NL", "NZ", "NG", "NO", "PE", "PL", "PT", "KR", "ES", "SE", "CH", "TR", "VN"}
	fakeImageTopics       = []string{"abstract", "animals", "business", "cats", "city", "food", "nightlife", "fashion", "people", "nature", "sports", "transport"}
	fakeAccountNames      = []string{"Checking Account", "Savings Account", "Money Market Account", "Investment Account", "Home Loan Account", "Credit Card Account", "Auto Loan Account", "Personal Loan Account"}
	fakeCurrencyCodes     = []string{"USD", "EUR", "GBP", "JPY", "CNY", "INR", "CHF", "CAD", "AUD", "SEK", "NOK", "DKK", "PLN", "BRL", "MXN", "ZAR", "KRW", "SGD", "NZD", "TRY"}
	fakeCurrencyNames     = []string{"US Dollar", "Euro", "Pound Sterling", "Yen", "Yuan Renminbi", "Indian Rupee", "Swiss Franc", "Canadian Dollar", "Australian Dollar", "Swedish Krona", "Norwegian Krone", "Danish Krone", "Zloty", "Brazilian Real", "Mexican Peso", "Rand", "Won", "Singapore Dollar"}
	fakeCompanySuffixes   = []string{"Inc", "LLC", "Group", "and Sons", "Ltd", "Partners", "Labs", "Co"}
	fakeBsBuzz            = []string{"implement", "utilize", "integrate", "streamline", "optimize", "evolve", "transform", "embrace", "enable", "orchestrate", "leverage", "reinvent", "aggregate", "architect", "enhance", "incentivize", "morph", "empower", "harness", "scale", "deploy", "synthesize", "deliver", "unleash"}
	fakeBsAdjectives      = []string{"clicks-and-mortar", "value-added", "vertical", "proactive", "robust", "revolutionary", "scalable", "leading-edge", "innovative", "intuitive", "strategic", "e-business", "mission-critical", "sticky", "one-to-one", "24/7", "end-to-end", "global", "granular", "frictionless", "virtual", "viral", "dynamic", "real-time", "cross-platform", "seamless", "turn-key", "holistic"}
	fakeBsNouns           = []string{"synergies", "paradigms", "markets", "partnerships", "infrastructures", "platforms", "initiatives", "channels", "eyeballs", "communities", "solutions", "action-items", "portals", "niches", "technologies", "content", "supply-chains", "convergence", "relationships", "architectures", "interfaces", "metrics", "experiences", "web services", "schemas", "applications", "deliverables", "networks"}
	fakeCatchAdjectives   = []string{"Adaptive", "Advanced", "Ameliorated", "Assimilated", "Automated", "Balanced", "Business-focused", "Centralized", "Cloned", "Compatible", "Configurable", "Cross-group", "Customizable", "Decentralized", "Devolved", "Digitized", "Distributed", "Down-sized", "Enhanced", "Ergonomic", "Exclusive", "Expanded", "Extended", "Face to face", "Focused", "Front-line", "Fully-configurable", "Future-proofed", "Grass-roots", "Horizontal", "Implemented", "Innovative", "Integrated", "Intuitive", "Inverse", "Managed", "Monitored", "Multi-layered", "Networked", "Open-source", "Optimized", "Organic", "Persistent", "Polarized", "Proactive", "Profit-focused", "Programmable", "Progressive", "Quality-focused", "Re-engineered", "Reactive", "Realigned", "Reduced", "Robust", "Seamless", "Secured", "Self-enabling", "Sharable", "Streamlined", "Switchable", "Synchronized", "Total", "Universal", "Upgradable", "User-centric", "Versatile", "Virtual", "Visionary"}
	fakeCatchDescriptors  = []string{"24 hour", "24/7", "3rd generation", "4th generation", "5th generation", "6th generation", "actuating", "analyzing", "asymmetric", "asynchronous", "attitude-oriented", "background", "bandwidth-monitored", "bi-directional", "bifurcated", "bottom-line", "clear-thinking", "client-driven", "client-server", "coherent", "cohesive", "composite", "context-sensitive", "contextually-based", "content-based", "dedicated", "demand-driven", "didactic", "directional", "discrete", "disintermediate", "dynamic", "eco-centric", "empowering", "encompassing", "even-keeled", "executive", "explicit", "exuding", "fault-tolerant", "foreground", "fresh-thinking", "full-range", "global", "grid-enabled", "heuristic", "high-level", "holistic", "homogeneous", "human-resource", "hybrid", "impactful", "incremental", "intangible", "interactive", "intermediate", "leading edge", "local", "logistical", "maximized", "methodical", "mission-critical", "mobile", "modular", "motivating", "multimedia", "multi-state", "multi-tasking", "national", "needs-based", "neutral", "next generation", "non-volatile", "object-oriented", "optimal", "optimizing", "radical", "real-time", "reciprocal", "regional", "responsive", "scalable", "secondary", "solution-oriented", "stable", "static", "systematic", "systemic", "system-worthy", "tangible", "tertiary", "transitional", "uniform", "upward-trending", "user-facing", "value-added", "web-enabled", "well-modulated", "zero administration", "zero defect", "zero tolerance"}
	fakeCatchNouns        = []string{"ability", "access", "adapter", "algorithm", "alliance", "analyzer", "application", "approach", "architecture", "archive", "artificial intelligence", "array", "attitude", "benchmark", "budgetary management", "capability", "capacity", "challenge", "circuit", "collaboration", "complexity", "concept", "conglomeration", "contingency", "core", "customer loyalty", "database", "data-warehouse", "definition", "emulation", "encoding", "encryption", "extranet", "firmware", "flexibility", "focus group", "forecast", "frame", "framework", "function", "functionalities", "Graphic Interface", "groupware", "Graphical User Interface", "hardware", "help-desk", "hierarchy", "hub", "implementation", "info-mediaries", "infrastructure", "initiative", "installation", "instruction set", "interface", "internet solution", "intranet", "knowledge user", "knowledge base", "local area network", "leverage", "matrices", "matrix", "methodology", "middleware", "migration", "model", "moderator", "monitoring", "moratorium", "neural-net", "open architecture", "open system", "orchestration", "paradigm", "parallelism", "policy", "portal", "pricing structure", "process improvement", "product", "productivity", "project", "projection", "protocol", "secured line", "service-desk", "software", "solution", "standardization", "strategy", "structure", "success", "superstructure", "support", "synergy", "system engine", "task-force", "throughput", "time-frame", "toolset", "utilisation", "website", "workforce"}
	fakeDomainWords       = []string{"acme", "alpha", "atlas", "beacon", "cobalt", "delta", "ember", "falcon", "harbor", "helix", "juniper", "keystone", "lumen", "meridian", "nimbus", "orbit", "pioneer", "quartz", "summit", "tundra", "vertex", "willow"}
	fakeFileExts          = []string{"pdf", "txt", "json", "xml", "csv", "html", "png", "jpg", "gif", "svg", "zip", "gz", "tar", "mp3", "wav", "mp4", "webm", "doc", "docx", "xls", "xlsx", "ppt", "md", "yaml", "bin"}
	fakeCommonFileExts    = []string{"pdf", "mpeg", "wav", "png", "jpeg", "gif", "mp4", "mp2", "m1v", "m2v", "htm", "html", "shtml", "txt"}
	fakeDirs              = []string{"/usr/local/bin", "/usr/bin", "/usr/lib", "/usr/share", "/var/log", "/var/tmp", "/var/lib", "/etc", "/opt/app", "/srv/data", "/home/user", "/home/user/docs", "/tmp", "/boot", "/lib", "/mnt", "/dev"}
	fakeProducts          = []string{"Chair", "Car", "Computer", "Keyboard", "Mouse", "Bike", "Ball", "Gloves", "Pants", "Shirt", "Table", "Shoes", "Hat", "Towels", "Soap", "Tuna", "Chicken", "Fish", "Cheese", "Bacon", "Pizza", "Salad", "Sausages", "Chips"}
	fakeProductAdjectives = []string{"Small", "Ergonomic", "Rustic", "Intelligent", "Gorgeous", "Incredible", "Fantastic", "Practical", "Sleek", "Awesome", "Generic", "Handcrafted", "Handmade", "Licensed", "Refined", "Unbranded", "Tasty"}
	fakeProductMaterials  = []string{"Steel", "Wooden", "Concrete", "Plastic", "Cotton", "Granite", "Rubber", "Metal", "Soft", "Fresh", "Frozen"}
	fakeDepartments       = []string{"Books", "Movies", "Music", "Games", "Electronics", "Computers", "Home", "Garden", "Tools", "Grocery", "Health", "Beauty", "Toys", "Kids", "Baby", "Clothing", "Shoes", "Jewelery", "Sports", "Outdoors", "Automotive", "Industrial"}
	fakeNouns             = []string{"driver", "protocol", "bandwidth", "panel", "microchip", "program", "port", "card", "array", "interface", "system", "sensor", "firewall", "hard drive", "pixel", "alarm", "feed", "monitor", "application", "transmitter", "bus", "circuit", "capacitor", "matrix"}
	fakeVerbs             = []string{"back up", "bypass", "hack", "override", "compress", "copy", "navigate", "index", "connect", "generate", "quantify", "calculate", "synthesize", "input", "transmit", "program", "reboot", "parse"}
	fakeIngVerbs          = []string{"backing up", "bypassing", "hacking", "overriding", "compressing", "copying", "navigating", "indexing", "connecting", "generating", "quantifying", "calculating", "synthesizing", "transmitting", "programming", "parsing"}
	fakeAdjectives        = []string{"auxiliary", "primary", "back-end", "digital", "open-source", "virtual", "cross-platform", "redundant", "online", "haptic", "multi-byte", "bluetooth", "wireless", "1080p", "neural", "optical", "solid state", "mobile"}
	fakeAllWords          = slices.Concat(fakeNouns, fakeVerbs, fakeAdjectives, fakeBsNouns, fakeProducts)
	fakeLorem             = []string{"lorem", "ipsum", "dolor", "sit", "amet", "consectetur", "adipiscing", "elit", "sed", "do", "eiusmod", "tempor", "incididunt", "ut", "labore", "et", "dolore", "magna", "aliqua", "enim", "ad", "minim", "veniam", "quis", "nostrud", "exercitation", "ullamco", "laboris", "nisi", "aliquip", "ex", "ea", "commodo", "consequat", "duis", "aute", "irure", "in", "reprehenderit", "voluptate", "velit", "esse", "cillum", "fugiat", "nulla", "pariatur", "excepteur", "sint", "occaecat", "cupidatat", "non", "proident", "sunt", "culpa", "qui", "officia", "deserunt", "mollit", "anim", "id", "est", "laborum"}
)
