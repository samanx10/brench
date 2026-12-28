package importer

import (
	"slices"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// postmanDocumented is Postman's list of dynamic variables
// (learning.postman.com, "Dynamic variables"), every section.
var postmanDocumented = strings.Fields(`
$guid $timestamp $isoTimestamp $randomUUID
$randomAlphaNumeric $randomBoolean $randomInt $randomColor $randomHexColor $randomAbbreviation
$randomIP $randomIPV6 $randomMACAddress $randomPassword $randomLocale $randomUserAgent $randomProtocol $randomSemver
$randomFirstName $randomLastName $randomFullName $randomNamePrefix $randomNameSuffix
$randomJobArea $randomJobDescriptor $randomJobTitle $randomJobType
$randomPhoneNumber $randomPhoneNumberExt $randomCity $randomStreetName $randomStreetAddress $randomCountry $randomCountryCode $randomLatitude $randomLongitude
$randomAvatarImage $randomImageUrl $randomAbstractImage $randomAnimalsImage $randomBusinessImage $randomCatsImage $randomCityImage $randomFoodImage $randomNightlifeImage $randomFashionImage $randomPeopleImage $randomNatureImage $randomSportsImage $randomTransportImage $randomImageDataUri
$randomBankAccount $randomBankAccountName $randomCreditCardMask $randomBankAccountBic $randomBankAccountIban $randomTransactionType $randomCurrencyCode $randomCurrencyName $randomCurrencySymbol $randomBitcoin
$randomCompanyName $randomCompanySuffix $randomBs $randomBsAdjective $randomBsBuzz $randomBsNoun
$randomCatchPhrase $randomCatchPhraseAdjective $randomCatchPhraseDescriptor $randomCatchPhraseNoun
$randomDatabaseColumn $randomDatabaseType $randomDatabaseCollation $randomDatabaseEngine
$randomDateFuture $randomDatePast $randomDateRecent $randomWeekday $randomMonth
$randomDomainName $randomDomainSuffix $randomDomainWord $randomEmail $randomExampleEmail $randomUserName $randomUrl
$randomFileName $randomFileType $randomFileExt $randomCommonFileName $randomCommonFileType $randomCommonFileExt $randomFilePath $randomDirectoryPath $randomMimeType
$randomPrice $randomProduct $randomProductAdjective $randomProductMaterial $randomProductName $randomDepartment
$randomNoun $randomVerb $randomIngverb $randomAdjective $randomWord $randomWords $randomPhrase
$randomLoremWord $randomLoremWords $randomLoremSentence $randomLoremSentences $randomLoremParagraph $randomLoremParagraphs $randomLoremText $randomLoremSlug $randomLoremLines
`)

// jetbrainsDocumented is the JetBrains HTTP client's list (HTTP Client
// variables), with argument examples.
var jetbrainsDocumented = []string{
	"$uuid", "$random.uuid", "$timestamp", "$isoTimestamp", "$randomInt",
	"$random.integer(100, 500)", "$random.integer()", "$random.float(10.5, 20.3)", "$random.float()",
	"$random.alphabetic(5)", "$random.alphanumeric(5)", "$random.hexadecimal(5)", "$random.email",
	"$env.USER",
}

// jetbrainsFakerClasses is the list of Java Faker classes it documents.
var jetbrainsFakerClasses = strings.Fields(`address beer bool business ChuckNorris code color commerce company crypto
educator finance hacker idNumber internet lorem name number phoneNumber shakespeare superhero team university`)

// checkTemplate fails when brench would refuse out in a request body.
func checkTemplate(t *testing.T, what, out string) {
	t.Helper()
	cfg := models.TestConfig{URL: "http://h.example/", Method: "POST", Body: out, DurationSeconds: 1, Workers: 1}
	if err := loadtest.CheckTemplates(cfg, nil); err != nil {
		t.Errorf("%s -> %s: %v", what, out, err)
	}
}

// TestPostmanDynamicListCovered: every documented Postman variable maps to
// a template brench accepts.
func TestPostmanDynamicListCovered(t *testing.T) {
	if len(postmanDocumented) != 118 {
		t.Fatalf("list has %d names", len(postmanDocumented))
	}
	for _, v := range postmanDocumented {
		out, ok := postmanDynamic(v)
		if !ok || out == "" {
			t.Errorf("%s does not map", v)
			continue
		}
		checkTemplate(t, v, out)
	}
	// and nothing in the table is undocumented (a typo would never match)
	for k := range postmanFake {
		if !slices.Contains(postmanDocumented, k) {
			t.Errorf("postmanFake has %s, which Postman does not document", k)
		}
	}
}

// TestJetBrainsDynamicListCovered: every documented JetBrains variable
// maps, and every Faker class either has methods brench maps or is listed
// as skipped with a reason.
func TestJetBrainsDynamicListCovered(t *testing.T) {
	for _, v := range jetbrainsDocumented {
		out, ok := commonDynamic(v)
		if !ok {
			t.Errorf("%s does not map", v)
			continue
		}
		if !strings.HasPrefix(out, "${env:") {
			checkTemplate(t, v, out)
		}
	}
	for _, c := range jetbrainsFakerClasses {
		_, mapped := jetbrainsClass(c)
		skipped := slices.Contains(jetbrainsFakerSkipped, c)
		if mapped == skipped {
			t.Errorf("faker class %s: mapped %v, skipped %v; want exactly one", c, mapped, skipped)
		}
		if skipped {
			if _, ok := commonDynamic("$random." + c + ".name"); ok {
				t.Errorf("%s mapped", c)
			}
			if why := dynamicReason("$random." + c + ".name"); !strings.Contains(why, "no fake "+c+" values") {
				t.Errorf("%s: reason %q", c, why)
			}
		}
	}
	for k, out := range jetbrainsFaker {
		class, _, _ := strings.Cut(k, ".")
		if !slices.Contains(jetbrainsFakerClasses, class) {
			t.Errorf("jetbrainsFaker has class %s, which JetBrains does not document", class)
		}
		got, ok := commonDynamic("$random." + k)
		if !ok || got != out {
			t.Errorf("$random.%s = %q, %v", k, got, ok)
		}
		checkTemplate(t, k, out)
	}
}

func TestJetBrainsDynamicValues(t *testing.T) {
	for _, c := range []struct{ expr, want, why string }{
		{"$random.integer(100, 500)", "{{randInt 100 500}}", ""},
		{"$random.integer()", "{{randInt 0 1001}}", ""},
		{"$random.float(10.5, 20.3)", "{{randFloat 10.5 20.3}}", ""},
		{"$random.float(-1,1)", "{{randFloat -1 1}}", ""},
		{"$random.float()", "{{randFloat 0 1000}}", ""},
		{"$random.alphabetic(5)", "{{randAlpha 5}}", ""},
		{"$random.hexadecimal(16)", "{{randHex 16}}", ""},
		{"$random.alphanumeric(8)", "{{randString 8}}", ""},
		{"$random.email", `{{fake "email"}}`, ""},
		{"$random.name.firstName", `{{fake "firstName"}}`, ""},
		{"$random.internet.ipV4Address", `{{fake "ipv4"}}`, ""},
		{"$dotenv API_KEY", "${env:API_KEY}", ""},
		{"$dotenv %API_KEY", "", ""},
		{"$random.hexadecimal(0)", "", ""},
		{`$random.locale.name.fullName("fr")`, "", "English only"},
		{"$random.beer.name", "", "no fake beer values"},
		{"$random.name.bloodGroup", "", "no equivalent for name.bloodGroup"},
		{"$aadToken", "", ""},
	} {
		got, ok := commonDynamic(c.expr)
		if c.want != "" {
			if !ok || got != c.want {
				t.Errorf("%s = %q, %v; want %q", c.expr, got, ok, c.want)
			}
			continue
		}
		if ok {
			t.Errorf("%s = %q; want refused", c.expr, got)
		}
		if why := dynamicReason(c.expr); !strings.Contains(why, c.why) || (c.why == "" && why != "") {
			t.Errorf("%s: reason %q, want %q", c.expr, why, c.why)
		}
	}
}

// TestImportFakeVariables: requests with faker variables are imported, not
// skipped; one brench cannot express is skipped with its reason.
func TestImportFakeVariables(t *testing.T) {
	src := `### create
POST https://api.example.com/users?ref={{$random.hexadecimal(8)}}
Content-Type: application/json
X-Key: {{$dotenv API_KEY}}

{"email": "{{$random.email}}", "name": "{{$random.name.fullName}}", "score": {{$random.float(1, 5)}}}

### beer
GET https://api.example.com/beer/{{$random.beer.name}}
`
	res, err := ImportHTTPFile([]byte(src), HTTPFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Why, "no fake beer values") {
		t.Fatalf("skipped: %+v", res.Skipped)
	}
	if res.Config.Scenario == nil || len(res.Config.Scenario.Steps) != 1 {
		t.Fatalf("config: %+v", res.Config)
	}
	cfg := res.Config.Scenario.Steps[0]
	if cfg.URL != `https://api.example.com/users?ref={{randHex 8}}` ||
		cfg.Body != `{"email": "{{fake "email"}}", "name": "{{fake "fullName"}}", "score": {{randFloat 1 5}}}` ||
		cfg.Headers["X-Key"] != "${env:API_KEY}" {
		t.Fatalf("config: %s %q %v", cfg.URL, cfg.Body, cfg.Headers)
	}
	if !slices.Equal(res.Env, []string{"API_KEY"}) {
		t.Fatalf("env: %v", res.Env)
	}

	pm := `{"info":{"name":"c","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
"item":[{"name":"signup","request":{"method":"POST","url":"https://api.example.com/signup",
"header":[{"key":"Content-Type","value":"application/json"}],
"body":{"mode":"raw","raw":"{\"first\":\"{{$randomFirstName}}\",\"email\":\"{{$randomEmail}}\",\"ip\":\"{{$randomIP}}\",\"when\":\"{{$randomDateFuture}}\",\"price\":{{$randomPrice}}}"}}}]}`
	pres, err := ImportPostman([]byte(pm), PostmanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(pres.Skipped) != 0 {
		t.Fatalf("skipped: %+v", pres.Skipped)
	}
	want := `{"first":"{{fake "firstName"}}","email":"{{fake "email"}}","ip":"{{fake "ipv4"}}","when":"{{fake "dateFuture"}}","price":{{fake "price"}}}`
	if pres.Config.Body != want {
		t.Fatalf("body %q", pres.Config.Body)
	}
}
