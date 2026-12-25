package loadtest

import (
	"context"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sync"
	"testing"
	"text/template"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// seededQueries runs one worker for 40 requests of a templated URL and
// returns the queries the server saw, in order, plus the result.
func seededQueries(t *testing.T, seed *uint64) ([]string, models.FinalResult) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.URL.RawQuery)
		mu.Unlock()
	}))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL + `/?n={{randInt 0 1000000}}&s={{randString 10}}&u={{uuid}}&i={{randItem "a" "b" "c" "d"}}&r={{.RandInt}}`,
		DurationSeconds: 30, Workers: 1, TimeoutSeconds: 5}
	e := NewEngine("seed", cfg, testLimits())
	e.SetMaxRequests(40)
	if seed != nil {
		e.SetSeed(*seed)
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 30*time.Second)
	mu.Lock()
	defer mu.Unlock()
	return append([]string(nil), got...), e.FinalResult()
}

func TestSeedRepeatsTemplateRandomness(t *testing.T) {
	seven, eight := uint64(7), uint64(8)
	a, fr := seededQueries(t, &seven)
	b, _ := seededQueries(t, &seven)
	c, _ := seededQueries(t, &eight)
	if len(a) != 40 || !slices.Equal(a, b) {
		t.Fatalf("same seed, different requests:\n%v\n%v", a, b)
	}
	if slices.Equal(a, c) {
		t.Fatal("seeds 7 and 8 sent the same requests")
	}
	if fr.Environment == nil || fr.Environment.Seed == nil || *fr.Environment.Seed != 7 {
		t.Fatalf("environment.seed: %+v", fr.Environment)
	}
	shape := regexp.MustCompile(`^n=\d+&s=[A-Za-z0-9]{10}&u=[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}&i=[abcd]&r=\d+$`)
	for _, q := range a {
		if !shape.MatchString(q) {
			t.Fatalf("query %q", q)
		}
	}
	// Without a seed every run differs and nothing is recorded.
	x, frx := seededQueries(t, nil)
	y, _ := seededQueries(t, nil)
	if slices.Equal(x, y) {
		t.Fatal("two unseeded runs sent the same requests")
	}
	if frx.Environment != nil && frx.Environment.Seed != nil {
		t.Fatal("unseeded run recorded a seed")
	}
}

func TestSeededWorkersAreIndependent(t *testing.T) {
	tmpl := template.Must(template.New("u").Funcs(templateFuncs).Parse(`{{randInt 0 1000000000}}-{{uuid}}`))
	e := &Engine{}
	e.SetSeed(42)
	draw := func(i int) []string {
		s := &sender{rng: e.senderRand(i), data: map[string]any{}}
		var out []string
		for range 5 {
			out = append(out, s.render(tmpl, ""))
		}
		return out
	}
	w0, w0again, w1 := draw(0), draw(0), draw(1)
	if !slices.Equal(w0, w0again) {
		t.Fatal("worker 0 did not repeat")
	}
	if slices.Equal(w0, w1) {
		t.Fatal("workers 0 and 1 drew the same values")
	}
	// The sender's copy never touches the shared template's functions.
	if s := (&sender{rng: rand.New(rand.NewPCG(1, 1)), data: map[string]any{}}); s.render(tmpl, "") == "" {
		t.Fatal("empty render")
	}
	if randItem(rand.New(rand.NewPCG(1, 2)), nil) != "" || len(randString(rand.New(rand.NewPCG(1, 2)), 1<<20)) != maxRandString {
		t.Fatal("randItem/randString bounds")
	}
}
