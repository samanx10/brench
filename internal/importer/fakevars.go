package importer

import (
	"regexp"
	"strconv"
	"strings"
)

// postmanFake maps Postman's dynamic variables (and Bruno's, which uses the
// same names) to brench templates, new per request. Every variable in
// Postman's documented list is here (TestPostmanDynamicListCovered).
// $guid, $randomUUID, $randomInt, $timestamp and $isoTimestamp are in
// commonDynamic.
var postmanFake = map[string]string{
	// text, numbers and colors
	"$randomAlphaNumeric": "{{randString 1}}",
	"$randomBoolean":      `{{fake "boolean"}}`,
	"$randomColor":        `{{fake "color"}}`,
	"$randomHexColor":     `{{fake "hexColor"}}`,
	"$randomAbbreviation": `{{fake "abbreviation"}}`,
	// internet and IP addresses
	"$randomIP":         `{{fake "ipv4"}}`,
	"$randomIPV6":       `{{fake "ipv6"}}`,
	"$randomMACAddress": `{{fake "mac"}}`,
	"$randomPassword":   `{{fake "password"}}`,
	"$randomLocale":     `{{fake "locale"}}`,
	"$randomUserAgent":  `{{fake "userAgent"}}`,
	"$randomProtocol":   `{{fake "protocol"}}`,
	"$randomSemver":     `{{fake "semver"}}`,
	// names
	"$randomFirstName":  `{{fake "firstName"}}`,
	"$randomLastName":   `{{fake "lastName"}}`,
	"$randomFullName":   `{{fake "fullName"}}`,
	"$randomNamePrefix": `{{fake "namePrefix"}}`,
	"$randomNameSuffix": `{{fake "nameSuffix"}}`,
	// profession
	"$randomJobArea":       `{{fake "jobArea"}}`,
	"$randomJobDescriptor": `{{fake "jobDescriptor"}}`,
	"$randomJobTitle":      `{{fake "jobTitle"}}`,
	"$randomJobType":       `{{fake "jobType"}}`,
	// phone, address and location
	"$randomPhoneNumber":    `{{fake "phone"}}`,
	"$randomPhoneNumberExt": `{{fake "phoneExt"}}`,
	"$randomCity":           `{{fake "city"}}`,
	"$randomStreetName":     `{{fake "streetName"}}`,
	"$randomStreetAddress":  `{{fake "streetAddress"}}`,
	"$randomCountry":        `{{fake "country"}}`,
	"$randomCountryCode":    `{{fake "countryCode"}}`,
	"$randomLatitude":       `{{fake "latitude"}}`,
	"$randomLongitude":      `{{fake "longitude"}}`,
	// images
	"$randomAvatarImage":    `{{fake "avatarUrl"}}`,
	"$randomImageUrl":       `{{fake "imageUrl"}}`,
	"$randomAbstractImage":  "https://images.example.com/640/480/abstract",
	"$randomAnimalsImage":   "https://images.example.com/640/480/animals",
	"$randomBusinessImage":  "https://images.example.com/640/480/business",
	"$randomCatsImage":      "https://images.example.com/640/480/cats",
	"$randomCityImage":      "https://images.example.com/640/480/city",
	"$randomFoodImage":      "https://images.example.com/640/480/food",
	"$randomNightlifeImage": "https://images.example.com/640/480/nightlife",
	"$randomFashionImage":   "https://images.example.com/640/480/fashion",
	"$randomPeopleImage":    "https://images.example.com/640/480/people",
	"$randomNatureImage":    "https://images.example.com/640/480/nature",
	"$randomSportsImage":    "https://images.example.com/640/480/sports",
	"$randomTransportImage": "https://images.example.com/640/480/transport",
	"$randomImageDataUri":   `{{fake "imageDataUri"}}`,
	// finance
	"$randomBankAccount":     `{{fake "bankAccount"}}`,
	"$randomBankAccountName": `{{fake "bankAccountName"}}`,
	"$randomCreditCardMask":  `{{fake "creditCardMask"}}`,
	"$randomBankAccountBic":  `{{fake "bic"}}`,
	"$randomBankAccountIban": `{{fake "iban"}}`,
	"$randomTransactionType": `{{fake "transactionType"}}`,
	"$randomCurrencyCode":    `{{fake "currencyCode"}}`,
	"$randomCurrencyName":    `{{fake "currencyName"}}`,
	"$randomCurrencySymbol":  `{{fake "currencySymbol"}}`,
	"$randomBitcoin":         `{{fake "bitcoin"}}`,
	// business
	"$randomCompanyName":           `{{fake "company"}}`,
	"$randomCompanySuffix":         `{{fake "companySuffix"}}`,
	"$randomBs":                    `{{fake "bs"}}`,
	"$randomBsAdjective":           `{{fake "bsAdjective"}}`,
	"$randomBsBuzz":                `{{fake "bsBuzz"}}`,
	"$randomBsNoun":                `{{fake "bsNoun"}}`,
	"$randomCatchPhrase":           `{{fake "catchPhrase"}}`,
	"$randomCatchPhraseAdjective":  `{{fake "catchPhraseAdjective"}}`,
	"$randomCatchPhraseDescriptor": `{{fake "catchPhraseDescriptor"}}`,
	"$randomCatchPhraseNoun":       `{{fake "catchPhraseNoun"}}`,
	// databases
	"$randomDatabaseColumn":    `{{fake "dbColumn"}}`,
	"$randomDatabaseType":      `{{fake "dbType"}}`,
	"$randomDatabaseCollation": `{{fake "dbCollation"}}`,
	"$randomDatabaseEngine":    `{{fake "dbEngine"}}`,
	// dates
	"$randomDateFuture": `{{fake "dateFuture"}}`,
	"$randomDatePast":   `{{fake "datePast"}}`,
	"$randomDateRecent": `{{fake "dateRecent"}}`,
	"$randomWeekday":    `{{fake "weekday"}}`,
	"$randomMonth":      `{{fake "month"}}`,
	// domains, emails and user names
	"$randomDomainName":   `{{fake "domain"}}`,
	"$randomDomainSuffix": `{{fake "domainSuffix"}}`,
	"$randomDomainWord":   `{{fake "domainWord"}}`,
	"$randomEmail":        `{{fake "email"}}`,
	"$randomExampleEmail": `{{fake "email"}}`,
	"$randomUserName":     `{{fake "userName"}}`,
	"$randomUrl":          `{{fake "url"}}`,
	// files and directories
	"$randomFileName":       `{{fake "fileName"}}`,
	"$randomFileType":       `{{fake "fileType"}}`,
	"$randomFileExt":        `{{fake "fileExt"}}`,
	"$randomCommonFileName": `{{fake "commonFileName"}}`,
	"$randomCommonFileType": `{{fake "commonFileType"}}`,
	"$randomCommonFileExt":  `{{fake "commonFileExt"}}`,
	"$randomFilePath":       `{{fake "filePath"}}`,
	"$randomDirectoryPath":  `{{fake "dirPath"}}`,
	"$randomMimeType":       `{{fake "mimeType"}}`,
	// stores
	"$randomPrice":            `{{fake "price"}}`,
	"$randomProduct":          `{{fake "product"}}`,
	"$randomProductAdjective": `{{fake "productAdjective"}}`,
	"$randomProductMaterial":  `{{fake "productMaterial"}}`,
	"$randomProductName":      `{{fake "productName"}}`,
	"$randomDepartment":       `{{fake "department"}}`,
	// grammar
	"$randomNoun":      `{{fake "noun"}}`,
	"$randomVerb":      `{{fake "verb"}}`,
	"$randomIngverb":   `{{fake "ingVerb"}}`,
	"$randomAdjective": `{{fake "adjective"}}`,
	"$randomWord":      `{{fake "word"}}`,
	"$randomWords":     `{{fake "words"}}`,
	"$randomPhrase":    `{{fake "phrase"}}`,
	// lorem ipsum
	"$randomLoremWord":       `{{fake "loremWord"}}`,
	"$randomLoremWords":      `{{fake "loremWords"}}`,
	"$randomLoremSentence":   `{{fake "loremSentence"}}`,
	"$randomLoremSentences":  `{{fake "loremSentences"}}`,
	"$randomLoremParagraph":  `{{fake "loremParagraph"}}`,
	"$randomLoremParagraphs": `{{fake "loremParagraphs"}}`,
	"$randomLoremText":       `{{fake "loremText"}}`,
	"$randomLoremSlug":       `{{fake "loremSlug"}}`,
	"$randomLoremLines":      `{{fake "loremLines"}}`,
}

// jetbrainsFaker maps the JetBrains HTTP client's Java Faker variables,
// {{$random.<class>.<method>}}, to brench templates. Only methods without
// arguments exist there; the classes brench has no values for are in
// jetbrainsFakerSkipped.
var jetbrainsFaker = map[string]string{
	"address.city":                `{{fake "city"}}`,
	"address.cityName":            `{{fake "city"}}`,
	"address.streetName":          `{{fake "streetName"}}`,
	"address.streetAddress":       `{{fake "streetAddress"}}`,
	"address.fullAddress":         `{{fake "fullAddress"}}`,
	"address.zipCode":             `{{fake "zipCode"}}`,
	"address.state":               `{{fake "state"}}`,
	"address.country":             `{{fake "country"}}`,
	"address.countryCode":         `{{fake "countryCode"}}`,
	"address.latitude":            `{{fake "latitude"}}`,
	"address.longitude":           `{{fake "longitude"}}`,
	"address.buildingNumber":      "{{randInt 1 10000}}",
	"bool.bool":                   `{{fake "boolean"}}`,
	"color.name":                  `{{fake "color"}}`,
	"color.hex":                   `{{fake "hexColor"}}`,
	"commerce.color":              `{{fake "color"}}`,
	"commerce.department":         `{{fake "department"}}`,
	"commerce.material":           `{{fake "productMaterial"}}`,
	"commerce.price":              `{{fake "price"}}`,
	"commerce.productName":        `{{fake "productName"}}`,
	"company.name":                `{{fake "company"}}`,
	"company.suffix":              `{{fake "companySuffix"}}`,
	"company.buzzword":            `{{fake "bsBuzz"}}`,
	"company.catchPhrase":         `{{fake "catchPhrase"}}`,
	"company.bs":                  `{{fake "bs"}}`,
	"company.url":                 `{{fake "url"}}`,
	"finance.iban":                `{{fake "iban"}}`,
	"finance.bic":                 `{{fake "bic"}}`,
	"internet.emailAddress":       `{{fake "email"}}`,
	"internet.safeEmailAddress":   `{{fake "email"}}`,
	"internet.url":                `{{fake "url"}}`,
	"internet.domainName":         `{{fake "domain"}}`,
	"internet.domainWord":         `{{fake "domainWord"}}`,
	"internet.domainSuffix":       `{{fake "domainSuffix"}}`,
	"internet.ipV4Address":        `{{fake "ipv4"}}`,
	"internet.publicIpV4Address":  `{{fake "ipv4"}}`,
	"internet.privateIpV4Address": `{{fake "ipv4"}}`,
	"internet.ipV6Address":        `{{fake "ipv6"}}`,
	"internet.macAddress":         `{{fake "mac"}}`,
	"internet.password":           `{{fake "password"}}`,
	"internet.userAgentAny":       `{{fake "userAgent"}}`,
	"internet.uuid":               "{{uuid}}",
	"internet.slug":               `{{fake "loremSlug"}}`,
	"internet.avatar":             `{{fake "avatarUrl"}}`,
	"internet.image":              `{{fake "imageUrl"}}`,
	"lorem.word":                  `{{fake "loremWord"}}`,
	"lorem.character":             "{{randAlpha 1}}",
	"lorem.sentence":              `{{fake "loremSentence"}}`,
	"lorem.paragraph":             `{{fake "loremParagraph"}}`,
	"name.firstName":              `{{fake "firstName"}}`,
	"name.lastName":               `{{fake "lastName"}}`,
	"name.fullName":               `{{fake "fullName"}}`,
	"name.name":                   `{{fake "fullName"}}`,
	"name.nameWithMiddle":         `{{fake "firstName"}} {{fake "fullName"}}`,
	"name.username":               `{{fake "userName"}}`,
	"name.prefix":                 `{{fake "namePrefix"}}`,
	"name.suffix":                 `{{fake "nameSuffix"}}`,
	"name.title":                  `{{fake "jobTitle"}}`,
	"number.digit":                "{{randInt 0 10}}",
	"number.randomDigit":          "{{randInt 0 10}}",
	"number.randomDigitNotZero":   "{{randInt 1 10}}",
	"number.randomNumber":         "{{randInt 0 1000000000}}",
	"phoneNumber.phoneNumber":     `{{fake "phone"}}`,
	"phoneNumber.cellPhone":       `{{fake "phone"}}`,
	"phoneNumber.extension":       "{{randInt 100 10000}}",
}

// jetbrainsFakerSkipped lists the Java Faker classes the JetBrains HTTP
// client documents that brench has no values for.
var jetbrainsFakerSkipped = []string{
	"beer", "business", "ChuckNorris", "code", "crypto", "educator", "hacker",
	"idNumber", "shakespeare", "superhero", "team", "university",
}

var (
	// $random.alphabetic(8), $random.hexadecimal(8), $random.float(1.5, 9)
	jbLenCallRe   = regexp.MustCompile(`^\$random\.(alphabetic|hexadecimal|alphanumeric)\(\s*(\d+)\s*\)$`)
	jbFloatCallRe = regexp.MustCompile(`^\$random\.float\(\s*(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)\s*\)$`)
)

// jetbrainsDynamic translates the JetBrains HTTP client's $random
// variables and REST Client's {{$dotenv NAME}}.
func jetbrainsDynamic(expr string) (string, bool) {
	name, args, _ := strings.Cut(expr, " ")
	args = strings.TrimSpace(args)
	if name == "$dotenv" {
		// REST Client reads NAME from the .env file next to the .http
		// file; brench takes it from the environment or --env-file .env.
		if f := strings.Fields(args); len(f) == 1 && !strings.HasPrefix(f[0], "%") && validEnvName(f[0]) {
			return "${env:" + f[0] + "}", true
		}
		return "", false
	}
	if m := jbLenCallRe.FindStringSubmatch(expr); m != nil {
		n, err := strconv.Atoi(m[2])
		if err != nil || n <= 0 || n > 4096 {
			return "", false
		}
		fn := map[string]string{"alphabetic": "randAlpha", "hexadecimal": "randHex", "alphanumeric": "randString"}[m[1]]
		return "{{" + fn + " " + m[2] + "}}", true
	}
	if m := jbFloatCallRe.FindStringSubmatch(expr); m != nil {
		return "{{randFloat " + m[1] + " " + m[2] + "}}", true
	}
	if args != "" {
		return "", false
	}
	switch name {
	case "$random.email":
		return `{{fake "email"}}`, true
	case "$random.integer", "$random.integer()":
		return "{{randInt 0 1001}}", true // 0 to 1000, as $randomInt
	case "$random.float", "$random.float()":
		return "{{randFloat 0 1000}}", true
	}
	if k, ok := strings.CutPrefix(name, "$random."); ok {
		if out, ok := jetbrainsFaker[k]; ok {
			return out, true
		}
	}
	return "", false
}

// fakerReason says why a JetBrains $random variable was not translated,
// or "".
func fakerReason(name string) string {
	k, ok := strings.CutPrefix(name, "$random.")
	if !ok {
		return ""
	}
	if strings.HasPrefix(k, "locale.") {
		return "brench's fake values are in English only; use a fixed value or a --data column"
	}
	class, method, _ := strings.Cut(k, ".")
	for _, c := range jetbrainsFakerSkipped {
		if strings.EqualFold(class, c) {
			return "brench has no fake " + c + " values; use a fixed value, {{randItem \"a\" \"b\"}} or a --data column"
		}
	}
	if method != "" {
		if _, known := jetbrainsClass(class); known {
			return "brench has no equivalent for " + class + "." + method + "; the " + class + " values it has are listed in docs/guide/import.md"
		}
	}
	return ""
}

// jetbrainsClass reports whether class has mapped methods.
func jetbrainsClass(class string) (string, bool) {
	for k := range jetbrainsFaker {
		if c, _, _ := strings.Cut(k, "."); c == class {
			return c, true
		}
	}
	return "", false
}

func validEnvName(s string) bool {
	for i, c := range s {
		if c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return false
	}
	return s != ""
}
