package loadtest

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// dataServer records the "u" query value of every request, in arrival
// order, and answers JSON.
type dataServer struct {
	mu   sync.Mutex
	seen []string
	srv  *httptest.Server
}

func newDataServer(t *testing.T, h http.HandlerFunc) *dataServer {
	t.Helper()
	d := &dataServer{}
	d.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.seen = append(d.seen, r.URL.Query().Get("u"))
		d.mu.Unlock()
		if h != nil {
			h(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok": true}`)
	}))
	t.Cleanup(d.srv.Close)
	return d
}

func (d *dataServer) got() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.seen...)
}

func userRows(n int) []map[string]string {
	rows := make([]map[string]string, n)
	for i := range rows {
		rows[i] = map[string]string{"user": fmt.Sprintf("u%02d", i), "email": fmt.Sprintf("u%02d@example.test", i)}
	}
	return rows
}

func runData(t *testing.T, cfg models.TestConfig, n int64, setup func(*Engine)) models.FinalResult {
	t.Helper()
	e := NewEngine("data", cfg, testLimits())
	if n > 0 {
		e.SetMaxRequests(n)
	}
	if setup != nil {
		setup(e)
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 30*time.Second)
	return e.FinalResult()
}

func TestDataSequentialOrderAndWrap(t *testing.T) {
	d := newDataServer(t, nil)
	cfg := models.TestConfig{URL: d.srv.URL + "/?u={{.Data.user}}", DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
		Data: &models.DataSource{Rows: userRows(4)}}
	fr := runData(t, cfg, 10, nil)
	want := []string{"u00", "u01", "u02", "u03", "u00", "u01", "u02", "u03", "u00", "u01"}
	if got := d.got(); !slices.Equal(got, want) {
		t.Fatalf("order: %v, want %v", got, want)
	}
	if len(fr.Data) != 1 || fr.Data[0].Rows != 4 || fr.Data[0].Mode != models.DataSequential || fr.Data[0].Used < 10 || fr.Data[0].Exhausted || fr.Data[0].Source != "inline" {
		t.Fatalf("data report: %+v", fr.Data)
	}
}

func TestDataSequentialStopEndsRunCleanly(t *testing.T) {
	d := newDataServer(t, nil)
	cfg := models.TestConfig{URL: d.srv.URL + "/?u={{.Data.user}}", DurationSeconds: 20, Workers: 3, TimeoutSeconds: 5,
		Data: &models.DataSource{Rows: userRows(7), OnEnd: models.DataOnEndStop}}
	start := time.Now()
	fr := runData(t, cfg, 0, nil)
	if time.Since(start) > 10*time.Second {
		t.Fatal("the run did not end when the data ran out")
	}
	got := d.got()
	sort.Strings(got)
	if want := []string{"u00", "u01", "u02", "u03", "u04", "u05", "u06"}; !slices.Equal(got, want) {
		t.Fatalf("rows sent: %v", got)
	}
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %s, want completed", fr.Test.Status)
	}
	if fr.Metrics.TotalRequests != 7 || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("requests %d failed %d", fr.Metrics.TotalRequests, fr.Metrics.FailedRequests)
	}
	if fr.DurationSec >= 20 {
		t.Fatalf("measured %v s: the window should end when the data ran out", fr.DurationSec)
	}
	r := fr.Data[0]
	if !r.Exhausted || r.Used != 7 || !strings.Contains(r.Note, "all 7 rows of inline were used") {
		t.Fatalf("report: %+v", r)
	}
}

func TestDataUniqueEachRowOnceManyWorkersConstantRate(t *testing.T) {
	d := newDataServer(t, nil)
	cfg := models.TestConfig{URL: d.srv.URL + "/?u={{.Data.user}}", DurationSeconds: 20, RequestsPerSecond: 200, MaxInFlight: 8, TimeoutSeconds: 5,
		Data: &models.DataSource{Rows: userRows(60), Mode: models.DataUnique}}
	fr := runData(t, cfg, 0, nil)
	got := d.got()
	if len(got) != 60 {
		t.Fatalf("%d requests, want 60 (one per row)", len(got))
	}
	seen := map[string]bool{}
	for _, u := range got {
		if seen[u] {
			t.Fatalf("row %s used twice", u)
		}
		seen[u] = true
	}
	if fr.Test.Status != models.StatusCompleted || !fr.Data[0].Exhausted || fr.Metrics.DroppedIterations > 2 {
		t.Fatalf("status %s data %+v dropped %d", fr.Test.Status, fr.Data, fr.Metrics.DroppedIterations)
	}
}

func TestDataRandomSeedRepeats(t *testing.T) {
	run := func(seed uint64) []string {
		d := newDataServer(t, nil)
		cfg := models.TestConfig{URL: d.srv.URL + "/?u={{.Data.user}}", DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
			Data: &models.DataSource{Rows: userRows(50), Mode: models.DataRandom}}
		runData(t, cfg, 30, func(e *Engine) { e.SetSeed(seed) })
		return d.got()
	}
	a, b, c := run(3), run(3), run(4)
	if len(a) != 30 || !slices.Equal(a, b) {
		t.Fatalf("same seed, different rows:\n%v\n%v", a, b)
	}
	if slices.Equal(a, c) {
		t.Fatal("seeds 3 and 4 picked the same rows")
	}
}

func TestDataPerWorkerAndRandomPicks(t *testing.T) {
	set, _ := dataSetFromRows(userRows(3))
	pw := &dataSource{set: set, mode: models.DataPerWorker, offset: 2}
	for w := range 5 {
		s := &sender{idx: w}
		for range 3 {
			if i, ok := pw.next(s); !ok || i != (w+2)%3 {
				t.Fatalf("worker %d got row %d, want %d", w, i, (w+2)%3)
			}
		}
	}
	rnd := &dataSource{set: set, mode: models.DataRandom}
	s := &sender{rng: rand.New(rand.NewPCG(1, 2))}
	hits := map[int]int{}
	for range 300 {
		i, ok := rnd.next(s)
		if !ok {
			t.Fatal("random ran out")
		}
		hits[i]++
	}
	if len(hits) != 3 {
		t.Fatalf("random picks: %v", hits)
	}
}

func TestDataTemplatesURLHeaderBodyAndStepData(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 256)
		n, _ := r.Body.Read(b)
		mu.Lock()
		lines = append(lines, r.URL.Path+"|"+r.Header.Get("X-User")+"|"+string(b[:n]))
		mu.Unlock()
	}))
	defer srv.Close()
	cfg := models.TestConfig{DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
		Data: &models.DataSource{Rows: []map[string]string{{"user": "ann", "plan": "free"}, {"user": "bob", "plan": "pro"}}},
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
			{Name: "login", Method: "POST", URL: srv.URL + "/login/{{.Data.user}}", Headers: map[string]string{"X-User": "{{.Data.user}}"}, Body: `{"plan":"{{.Data.plan}}"}`},
			{Name: "buy", Method: "POST", URL: srv.URL + "/buy/{{.Data.user}}", Body: `{{.Data.sku}}/{{.Data.plan}}`,
				Data: &models.DataSource{Rows: []map[string]string{{"sku": "s1", "plan": "p1"}, {"sku": "s2", "plan": "p2"}, {"sku": "s3", "plan": "p3"}}}},
		}}}
	runData(t, cfg, 3, nil) // -n counts iterations of a sequence
	// The step's own row joins the run's row; its columns win (plan).
	want := []string{
		`/login/ann|ann|{"plan":"free"}`, `/buy/ann||s1/p1`,
		`/login/bob|bob|{"plan":"pro"}`, `/buy/bob||s2/p2`,
		`/login/ann|ann|{"plan":"free"}`, `/buy/ann||s3/p3`,
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(lines, want) {
		t.Fatalf("requests:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

func TestDataRowFillDoesNotAllocate(t *testing.T) {
	set, _ := dataSetFromRows(userRows(100))
	src := &dataSource{set: set, mode: models.DataSequential}
	p := &plan{data: src, steps: []preparedStep{{}}}
	s := &sender{e: &Engine{plan: p}, stepRow: -1}
	s.dataRow(0, &p.steps[0]) // first use makes the map
	allocs := testing.AllocsPerRun(1000, func() {
		i, _ := src.next(s)
		s.topRow = i
		if m := s.dataRow(0, &p.steps[0]); m["user"] == "" {
			t.Fatal("empty row")
		}
	})
	if allocs != 0 {
		t.Fatalf("%v allocations per row", allocs)
	}
}

func TestLoadDataFileFormats(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	csvPath := write("users.csv", "\xef\xbb\xbfemail, password\r\na@x.test,p1\r\n\"b,c@x.test\",\"p\"\"2\"\r\n")
	ds, err := LoadDataFile(csvPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ds.cols, []string{"email", "password"}) || ds.Len() != 2 || ds.rows[1][0] != "b,c@x.test" || ds.rows[1][1] != `p"2` || ds.name != "users.csv" {
		t.Fatalf("csv: %+v", ds)
	}
	tsv, err := LoadDataFile(write("a.tsv", "id\tname\n1\tone two\n"), "")
	if err != nil || tsv.rows[0][1] != "one two" {
		t.Fatalf("tsv: %+v %v", tsv, err)
	}
	js, err := LoadDataFile(write("u.json", `[{"id": 12345678901234, "name": "x", "tags": ["a"]}, {"id": 2, "extra": true}]`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(js.cols, []string{"extra", "id", "name", "tags"}) || js.rows[0][1] != "12345678901234" || js.rows[0][3] != `["a"]` || js.rows[1][0] != "true" || js.rows[1][2] != "" {
		t.Fatalf("json: %+v", js)
	}
	vals, err := LoadDataFile(write("v.json", `["a", 2]`), "")
	if err != nil || !slices.Equal(vals.cols, []string{"value"}) || vals.Len() != 2 {
		t.Fatalf("json values: %+v %v", vals, err)
	}
	txt, err := LoadDataFile(write("ids.txt", "10\r\n\n  \n20\n"), "")
	if err != nil || !slices.Equal(txt.cols, []string{"line"}) || txt.Len() != 2 || txt.rows[1][0] != "20" {
		t.Fatalf("text: %+v %v", txt, err)
	}
	// a byte order mark (Notepad, Excel) is not part of the first value
	bomTxt, err := LoadDataFile(write("bom.txt", "\xef\xbb\xbfAnn Lee\nBo\n"), "")
	if err != nil || bomTxt.rows[0][0] != "Ann Lee" {
		t.Fatalf("text with BOM: %+v %v", bomTxt, err)
	}
	bomJS, err := LoadDataFile(write("bom.json", "\xef\xbb\xbf[{\"id\": 1}]"), "")
	if err != nil || bomJS.rows[0][0] != "1" {
		t.Fatalf("json with BOM: %+v %v", bomJS, err)
	}
	if _, err := LoadDataFile(write("u16.csv", "\xff\xfei\x00d\x00\n\x001\x00\n\x00"), ""); err == nil || !strings.Contains(err.Error(), "UTF-16") {
		t.Errorf("UTF-16 file: %v", err)
	}
	for name, body := range map[string]string{
		"dup.csv":    "a,a\n1,2\n",
		"ragged.csv": "a,b\n1\n",
		"empty.csv":  "a,b\n",
		"obj.json":   `{"a": 1}`,
		"mixed.json": `[{"a": 1}, 2]`,
	} {
		if _, err := LoadDataFile(write(name, body), ""); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := LoadDataFile(filepath.Join(dir, "nope.csv"), ""); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing file: %v", err)
	}
	if _, err := LoadDataFile(csvPath, "xml"); err == nil {
		t.Error("unknown format accepted")
	}
}

func TestDataFileNeedsLocalLoad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "u.csv")
	if err := os.WriteFile(p, []byte("user\nzed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := newDataServer(t, nil)
	cfg := models.TestConfig{URL: d.srv.URL + "/?u={{.Data.user}}", DurationSeconds: 5, Workers: 1, TimeoutSeconds: 5, Data: &models.DataSource{File: p}}
	e := NewEngine("nofile", cfg, testLimits())
	if err := e.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "was not loaded") {
		t.Fatalf("an engine read a data file by itself: %v", err)
	}
	sets, err := LoadDataSets(cfg)
	if err != nil {
		t.Fatal(err)
	}
	fr := runData(t, cfg, 2, func(e *Engine) { e.SetDataSets(sets) })
	if got := d.got(); !slices.Equal(got, []string{"zed", "zed"}) || fr.Data[0].Source != "u.csv" {
		t.Fatalf("got %v, report %+v", got, fr.Data)
	}
}

func TestDataValidation(t *testing.T) {
	base := models.TestConfig{URL: "http://127.0.0.1:1/", DurationSeconds: 5, Workers: 1, TimeoutSeconds: 5}
	for name, d := range map[string]*models.DataSource{
		"no rows":      {},
		"both":         {File: "a.csv", Rows: userRows(1)},
		"bad mode":     {Rows: userRows(1), Mode: "shuffle"},
		"bad onEnd":    {Rows: userRows(1), OnEnd: "loop"},
		"onEnd unique": {Rows: userRows(1), Mode: models.DataUnique, OnEnd: models.DataOnEndStop},
		"empty row":    {Rows: []map[string]string{{}}},
		"stored":       {File: "", RowCount: 5},
	} {
		c := base
		c.Data = d
		if err := ValidateConfig(c, testLimits()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	c := base
	c.Protocol, c.URL = models.ProtocolWebSocket, "ws://127.0.0.1:1/"
	c.WebSocket = &models.WebSocketConfig{Message: "hi"}
	c.Data = &models.DataSource{Rows: userRows(1)}
	if err := ValidateConfig(c, testLimits()); err == nil || !strings.Contains(err.Error(), "HTTP") {
		t.Errorf("websocket with data: %v", err)
	}
}

func TestCheckRemoteRefusesDataFilesAndCapsRows(t *testing.T) {
	c := models.TestConfig{Data: &models.DataSource{File: "/home/me/users.csv"}}
	if err := CheckRemoteConfig(c); err == nil || !strings.Contains(err.Error(), "data.file") {
		t.Fatalf("file: %v", err)
	}
	if err := CheckAgentConfig(c); err == nil {
		t.Fatal("agent read a file path")
	}
	c = models.TestConfig{Scenario: &models.Scenario{Steps: []models.Step{{Data: &models.DataSource{File: "x.csv"}}}}}
	if err := CheckRemoteConfig(c); err == nil || !strings.Contains(err.Error(), "scenario.steps[0].data.file") {
		t.Fatalf("step file: %v", err)
	}
	c = models.TestConfig{Data: &models.DataSource{Rows: userRows(MaxInlineDataRows + 1)}}
	if err := CheckRemoteConfig(c); err == nil || !strings.Contains(err.Error(), "row limit") {
		t.Fatalf("rows: %v", err)
	}
	if err := CheckAgentConfig(c); err != nil {
		t.Fatalf("agent refused a controller's rows: %v", err)
	}
	big := []map[string]string{{"v": strings.Repeat("x", MaxInlineDataBytes+1)}}
	if err := CheckRemoteConfig(models.TestConfig{Data: &models.DataSource{Rows: big}}); err == nil {
		t.Fatal("inline data over the byte cap accepted")
	}
	if err := CheckRemoteConfig(models.TestConfig{Data: &models.DataSource{Rows: userRows(10)}}); err != nil {
		t.Fatalf("small inline rows refused: %v", err)
	}
}

func TestRedactDataKeepsShapeOnly(t *testing.T) {
	rows := []map[string]string{{"email": "secret@x.test", "region": "eu"}, {"email": "two@x.test", "region": "us"}}
	c := models.TestConfig{
		Data:     &models.DataSource{Rows: rows, Public: []string{"region"}},
		Scenario: &models.Scenario{Steps: []models.Step{{Data: &models.DataSource{File: `C:\Users\me\data\cards.csv`}}}},
	}
	out := RedactProtocol(c)
	b, _ := json.Marshal(out)
	s := string(b)
	for _, bad := range []string{"secret@x.test", "two@x.test", `Users`, `me\\`} {
		if strings.Contains(s, bad) {
			t.Fatalf("redacted config holds %q: %s", bad, s)
		}
	}
	if out.Data.RowCount != 2 || !slices.Equal(out.Data.Columns, []string{"email", "region"}) || len(out.Data.Rows) != 2 || out.Data.Rows[1]["region"] != "us" {
		t.Fatalf("shape: %+v", out.Data)
	}
	if out.Scenario.Steps[0].Data.File != "cards.csv" {
		t.Fatalf("file: %q", out.Scenario.Steps[0].Data.File)
	}
	if c.Data.Rows[0]["email"] != "secret@x.test" {
		t.Fatal("redaction changed the caller's config")
	}
	again := RedactCredentials(out)
	if again.Data.RowCount != 2 {
		t.Fatalf("not idempotent: %+v", again.Data)
	}
	if !strings.Contains(s, "eu") {
		t.Fatal("public column dropped")
	}
}

func TestPartitionDataDealsRows(t *testing.T) {
	c := models.TestConfig{Data: &models.DataSource{Rows: userRows(7), Mode: models.DataUnique}}
	seen := map[string]int{}
	for i := range 3 {
		p, err := PartitionData(c, i, 3, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Data.Rows {
			seen[r["user"]]++
		}
	}
	if len(seen) != 7 {
		t.Fatalf("rows: %v", seen)
	}
	for u, n := range seen {
		if n != 1 {
			t.Fatalf("%s dealt %d times", u, n)
		}
	}
	if _, err := PartitionData(models.TestConfig{Data: &models.DataSource{Rows: userRows(2), Mode: models.DataUnique}}, 0, 3, 0); err == nil {
		t.Fatal("unique with fewer rows than agents accepted")
	}
	p, _ := PartitionData(models.TestConfig{Data: &models.DataSource{Rows: userRows(4), Mode: models.DataPerWorker}}, 1, 2, 5)
	if len(p.Data.Rows) != 4 || p.Data.WorkerOffset != 5 {
		t.Fatalf("per-worker share: %+v", p.Data)
	}
}

func TestExtractListAndRandItem(t *testing.T) {
	var mu sync.Mutex
	var picked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/list" {
			fmt.Fprint(w, `{"items": [{"id": "p1"}, {"id": "p2"}, {"id": "p3"}]}`)
			return
		}
		mu.Lock()
		picked = append(picked, r.URL.Path)
		mu.Unlock()
	}))
	defer srv.Close()
	cfg := models.TestConfig{DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5, Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
		{Name: "list", URL: srv.URL + "/list", Extract: map[string]string{"ids": "items[*].id"}},
		{Name: "first", URL: srv.URL + "/first/{{index .Vars.ids 0}}/{{len .Vars.ids}}"},
		{Name: "any", URL: srv.URL + "/any/{{randItem .Vars.ids}}"},
	}}}
	runData(t, cfg, 60, nil)
	mu.Lock()
	defer mu.Unlock()
	anyHits := map[string]bool{}
	for _, p := range picked {
		switch {
		case strings.HasPrefix(p, "/first/"):
			if p != "/first/p1/3" {
				t.Fatalf("index/len: %s", p)
			}
		case strings.HasPrefix(p, "/any/"):
			anyHits[p] = true
		}
	}
	if len(anyHits) != 3 {
		t.Fatalf("randItem over the list picked %v", anyHits)
	}
	if got := lookupAll(map[string]any{"a": []any{map[string]any{"b": 1}, map[string]any{"c": 2}, map[string]any{"b": "x"}}}, []string{"a", "*", "b"}, nil); !slices.Equal(got, []string{"1", "x"}) {
		t.Fatalf("lookupAll: %v", got)
	}
}

func TestChecksCountedPerCheck(t *testing.T) {
	var n int64
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		k := n
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if k%4 == 0 {
			w.WriteHeader(500)
			fmt.Fprint(w, `{"error": "boom"}`)
			return
		}
		fmt.Fprintf(w, `{"data": {"id": %d, "price": %d}, "msg": "welcome"}`, k, k%10)
	}))
	defer srv.Close()
	ex := true
	lt := 5.0
	cfg := models.TestConfig{URL: srv.URL + "/", DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
		Check: []models.Check{
			{Status: "200"},
			{Status: "2xx,500"},
			{JSON: "data.id", Exists: &ex},
			{JSON: "data.price", LT: &lt},
			{Contains: "welcome"},
			{Header: "content-type", Contains: "json"},
			{MaxMs: 10_000, Name: "fast"},
			{JSON: "error", Exists: new(bool)},
		}}
	fr := runData(t, cfg, 40, nil)
	if len(fr.Checks) != 8 {
		t.Fatalf("checks: %+v", fr.Checks)
	}
	want := map[string][2]int64{
		"status is 200":                       {30, 10},
		"status is 2xx or 500":                {40, 0},
		"json data.id exists":                 {30, 10},
		`body contains "welcome"`:             {30, 10},
		`header Content-Type contains "json"`: {40, 0},
		"fast":                                {40, 0},
		"json error is absent":                {30, 10},
	}
	for _, c := range fr.Checks {
		if c.Step != "" {
			t.Fatalf("single-URL check has a step: %+v", c)
		}
		if w, ok := want[c.Name]; ok && (c.Passes != w[0] || c.Fails != w[1]) {
			t.Errorf("%s: %d/%d, want %d/%d", c.Name, c.Passes, c.Fails, w[0], w[1])
		}
		if c.Passes+c.Fails != 40 {
			t.Errorf("%s evaluated %d times", c.Name, c.Passes+c.Fails)
		}
	}
	if fr.Metrics.FailedRequests != 10 {
		t.Fatalf("failed requests %d: checks must not change request outcomes", fr.Metrics.FailedRequests)
	}
	// checks>99% misses, checks>70% meets (230 of 280 passed).
	if s := EvaluateSLO("checks>99%", fr); s == nil || s.Pass {
		t.Fatalf("slo checks>99%%: %+v", s)
	}
	if s := EvaluateSLO("checks>70%", fr); s == nil || !s.Pass {
		t.Fatalf("slo checks>70%%: %+v", s)
	}
}

func TestChecksNetworkErrorFailsEveryCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	cfg := models.TestConfig{URL: url + "/", DurationSeconds: 20, Workers: 1, TimeoutSeconds: 2,
		Check: []models.Check{{Status: "2xx"}, {MaxMs: 60_000}}}
	fr := runData(t, cfg, 5, nil)
	for _, c := range fr.Checks {
		if c.Passes != 0 || c.Fails != 5 {
			t.Fatalf("%+v", c)
		}
	}
}

func TestCompileCheckErrorsAndNames(t *testing.T) {
	f := 1.0
	for _, c := range []models.Check{
		{},
		{Status: "200", Header: "X"},
		{Status: "abc"},
		{Status: "700"},
		{Status: "300-200"},
		{Equals: ptrText("x")},
		{Contains: "a", LT: &f},
		{Header: "X", GT: &f},
		{Matches: "("},
		{NotMatches: "("},
		{NotMatches: "x", Equals: ptrText("y")},
		{JSON: "a..b"},
		{JSON: "items[*].id"},
		{JSON: "items.*", Exists: new(bool)},
		{MaxMs: -1},
	} {
		if _, err := compileCheck(c); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	cc, err := compileCheck(models.Check{JSON: "items.0.price", GTE: &f, LT: ptr(9.5)})
	if err != nil || cc.name != "json items.0.price < 9.5 and >= 1" && cc.name != "json items.0.price >= 1 and < 9.5" {
		t.Fatalf("%q %v", cc.name, err)
	}
	for in, want := range map[string]string{"status=2xx": "status is 2xx", "contains=hi": `body contains "hi"`, "header=ETag": "header Etag exists",
		"json=data.id=7": `json data.id is "7"`, "max-ms=250": "latency under 250ms", "header=Content-Type~json": `header Content-Type contains "json"`,
		"not-matches=err(or)?": "body does not match /err(or)?/", "notmatches=x": "body does not match /x/"} {
		c, err := ParseCheckFlag(in)
		if err != nil {
			t.Fatal(err)
		}
		cc, _ := compileCheck(c)
		if cc.name != want {
			t.Errorf("%s: %q, want %q", in, cc.name, want)
		}
	}
	for _, bad := range []string{"status", "speed=1", "max-ms=fast", "status=99", "not-matches=("} {
		if _, err := ParseCheckFlag(bad); err == nil {
			t.Errorf("--check %s accepted", bad)
		}
	}
	var tx models.Text
	if err := json.Unmarshal([]byte(`[200, "201"]`), &tx); err != nil || tx != "200,201" {
		t.Fatalf("Text: %q %v", tx, err)
	}
	if err := json.Unmarshal([]byte(`404`), &tx); err != nil || tx != "404" {
		t.Fatalf("Text: %q %v", tx, err)
	}
}

func ptr[T any](v T) *T { return &v }
