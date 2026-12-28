package importer

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestScriptChecks: test-script assertions from Postman's docs and common
// collections, JetBrains handlers and Bruno tests, as brench checks.
func TestScriptChecks(t *testing.T) {
	for _, c := range []struct {
		line, want string // want: the check as flow YAML; "" = not translated
	}{
		{`pm.expect(pm.response.json().name).to.eql("Ada");`, `{json: name, equals: Ada}`},
		{`pm.expect(jsonData.user.id).to.equal(42)`, `{json: user.id, equals: "42"}`},
		{`pm.expect(jsonData.items[0].price).to.be.above(0);`, `{json: items.0.price, gt: 0}`},
		{`pm.expect(jsonData.total).to.be.at.least(1)`, `{json: total, gte: 1}`},
		{`pm.expect(jsonData.total).to.be.below(100)`, `{json: total, lt: 100}`},
		{`pm.expect(jsonData.total).to.be.at.most(100)`, `{json: total, lte: 100}`},
		{`pm.expect(jsonData.token).to.exist;`, `{json: token, exists: true}`},
		{`pm.expect(jsonData.error).to.be.undefined;`, `{json: error, exists: false}`},
		{`pm.expect(jsonData.error).to.not.exist`, `{json: error, exists: false}`},
		{`pm.expect(jsonData).to.have.property("id")`, `{json: id, exists: true}`},
		{`pm.expect(jsonData.user).to.have.property('role', 'admin')`, `{json: user.role, equals: admin}`},
		{`pm.expect(jsonData.name).to.include("Ad")`, `{json: name, contains: Ad}`},
		{`pm.expect(jsonData.email).to.match(/@example\.com$/)`, `{json: email, matches: '@example\.com$'}`},
		{`pm.expect(pm.response.text()).to.include("success")`, `{contains: success}`},
		{`pm.expect(pm.response.text()).to.not.include("error")`, `{notContains: error}`},
		{`pm.expect(pm.response.responseTime).to.be.below(200);`, `{maxMs: 200}`},
		{`pm.expect(pm.response.code).to.be.oneOf([200, 201, 202]);`, `{status: "200,201,202"}`},
		{`pm.expect(pm.response.headers.get("Content-Type")).to.include("application/json");`, `{header: Content-Type, contains: application/json}`},
		{`pm.expect(pm.response.headers.get('X-Cache')).to.eql('HIT')`, `{header: X-Cache, equals: HIT}`},
		{`pm.response.to.have.header("Content-Type");`, `{header: Content-Type}`},
		{`pm.response.to.have.header("Content-Type", "application/json")`, `{header: Content-Type, equals: application/json}`},
		{`pm.response.to.not.have.header("X-Debug")`, `{header: X-Debug, exists: false}`},
		{`pm.response.to.be.ok;`, `{status: "200"}`},
		{`pm.response.to.be.success`, `{status: 2xx}`},
		{`pm.response.to.be.json;`, `{header: Content-Type, contains: json}`},
		{`pm.response.to.have.jsonBody("data.id")`, `{json: data.id, exists: true}`},
		{`pm.response.to.not.have.jsonBody("error")`, `{json: error, exists: false}`},
		{`tests["Status code is 200"] = responseCode.code === 200;`, `{status: "200"}`},
		{`tests["Body has token"] = responseBody.has("token");`, `{contains: token}`},
		{`tests["Fast"] = responseTime < 300;`, `{maxMs: 300}`},
		{`client.assert(response.body.status === "ok", "status field")`, `{json: status, equals: ok}`},
		{`client.assert(response.headers.valueOf("X-Id") === "7")`, `{header: X-Id, equals: "7"}`},
		{`expect(res.body.count).to.be.greaterThan(2)`, `{json: count, gt: 2}`},
		// Not translated: computed values, types, lengths, variables, !=.
		{`pm.expect(jsonData.items).to.have.lengthOf(3)`, ``},
		{`pm.expect(jsonData.id).to.be.a("string")`, ``},
		{`pm.expect(jsonData.id).to.eql(pm.environment.get("id"))`, ``},
		{`pm.expect(jsonData).to.eql({a: 1})`, ``},
		{`pm.expect(jsonData.x).to.eql("{{id}}")`, ``},
		{`pm.expect(pm.response.json().length).to.eql(3)`, ``},
		{`client.assert(response.body.x !== 1)`, ``},
		{`pm.expect(pm.response.status).to.eql("OK")`, ``},
		{`console.log(jsonData)`, ``},
	} {
		roots := map[string]bool{"pm.response.json()": true, "jsonData": true, "response.body": true, "res.body": true}
		got, ok := scriptCheck(c.line, roots)
		if c.want == "" {
			if ok {
				t.Errorf("%s: translated as %+v; want not", c.line, got)
			}
			continue
		}
		if !ok {
			t.Errorf("%s: not translated; want %s", c.line, c.want)
			continue
		}
		got.Name = "" // names: TestReadScriptNamesChecks
		b, _ := yaml.Marshal(got)
		var gotMap, wantMap map[string]any
		_ = yaml.Unmarshal(b, &gotMap)
		if err := yaml.Unmarshal([]byte(c.want), &wantMap); err != nil {
			t.Fatal(err)
		}
		if gb, wb := mustYAML(gotMap), mustYAML(wantMap); gb != wb {
			t.Errorf("%s:\n got %s\nwant %s", c.line, gb, wb)
		}
	}
}

func mustYAML(v any) string {
	b, _ := yaml.Marshal(v)
	return strings.TrimSpace(string(b))
}

// TestReadScriptNamesChecks: checks inside pm.test blocks take the test's
// name; a test with two checks numbers the second; lines brench cannot do
// are returned one by one.
func TestReadScriptNamesChecks(t *testing.T) {
	lines := strings.Split(`var jsonData = pm.response.json();
pm.test("Status code is 201", function () { pm.response.to.have.status(201); });
pm.test("user is right", function () {
    pm.expect(jsonData.name).to.eql("Ada");
    pm.expect(jsonData.age).to.be.above(18);
    pm.expect(jsonData.tags).to.have.lengthOf(2);
});
pm.collectionVariables.set("userId", jsonData.id);
pm.expect(pm.response.responseTime).to.be.below(500);
postman.setNextRequest("Delete user");`, "\n")
	var r apiRequest
	rest := readScript(lines, &r, "pm.response.json()")
	if r.Status != "201" || r.Sets["userId"] != "id" {
		t.Fatalf("status %q sets %v", r.Status, r.Sets)
	}
	var names []string
	for _, c := range r.Checks {
		names = append(names, c.Name)
	}
	if strings.Join(names, "|") != "user is right|user is right (2)|" {
		t.Fatalf("check names %q", names)
	}
	if len(rest) != 2 || !strings.Contains(rest[0], "lengthOf") || !strings.Contains(rest[1], "setNextRequest") {
		t.Fatalf("rest %q", rest)
	}
}
