package loadtest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestParseServerTiming(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want string // name:dur:desc entries joined by space; "-" = no dur
	}{
		{[]string{"db;dur=53.2, cache;desc=miss, app;dur=12"}, "db:53.2: cache:-:miss app:12:"},
		{[]string{`cache;desc="hit, warm";dur=1`}, "cache:1:hit, warm"},
		{[]string{"db;dur=1", "db;dur=2"}, "db:1: db:2:"},
		{[]string{"total;dur=100;desc=all"}, "total:100:all"},
		{[]string{"DB ; DUR = 7 ; DESC = x"}, "DB:7:x"},
		{[]string{"bad name;dur=1, ok;dur=2"}, "ok:2:"},
		{[]string{"neg;dur=-1, nan;dur=NaN, x;dur=abc"}, "neg:-: nan:-: x:-:"},
		{[]string{"", ",,", " ; "}, ""},
		{[]string{"a;dur=1;dur=2"}, "a:1:"},
		{[]string{strings.Repeat("m;dur=1,", 40)}, strings.TrimSpace(strings.Repeat("m:1: ", stMaxEntries))},
		{[]string{strings.Repeat("x", 3000) + ";dur=1"}, ""},
		{[]string{"a;dur=5," + strings.Repeat(" ", 2030) + "b;dur=12345"}, "a:5:"},
	} {
		got := parseServerTiming(tc.in, nil)
		var parts []string
		for _, e := range got {
			d := "-"
			if e.hasDur {
				d = fmt.Sprint(e.dur)
			}
			parts = append(parts, e.name+":"+d+":"+e.desc)
		}
		if g := strings.Join(parts, " "); g != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.in, g, tc.want)
		}
	}
}

func TestParseServerTimingNoAllocs(t *testing.T) {
	v := []string{"db;dur=53.2, cache;desc=miss, app;dur=12"}
	buf := make([]stEntry, 0, stMaxEntries)
	if n := testing.AllocsPerRun(1000, func() { buf = parseServerTiming(v, buf[:0]) }); n != 0 {
		t.Fatalf("parse allocates %.0f times", n)
	}
}

func TestSafeDesc(t *testing.T) {
	for in, want := range map[string]string{
		"hit": "hit", "MISS": "MISS", "": "", "db-primary-1": "db-primary-1",
		"db1.internal.example": "other", "10.0.0.4": "other", "a:b": "other", "/var/x": "other",
		"user@x": "other", strings.Repeat("a", 40): "other", "two words": "other",
	} {
		if got := safeDesc(in); got != want {
			t.Errorf("safeDesc(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestServerTimingReport(t *testing.T) {
	a := newServerTimingAcc()
	for i := range 100 {
		db := 10.0
		if i == 99 {
			db = 90
		}
		a.record(parseServerTiming([]string{fmt.Sprintf("db;dur=%g, app;dur=10, cache;desc=%s", db, map[bool]string{true: "hit", false: "miss"}[i%4 != 0])}, nil))
	}
	r := a.report()
	if r.Responses != 100 || r.TotalFrom != "sum" || len(r.Metrics) != 3 {
		t.Fatalf("report %+v", r)
	}
	db := r.Metrics[0]
	if db.Name != "db" || db.Count != 100 || db.Dur.Count != 100 {
		t.Fatalf("first metric %+v", db)
	}
	// db: 99*10+90 = 1080 of 1080+1000 ms in all.
	if db.SharePct < 51.5 || db.SharePct > 52.5 {
		t.Fatalf("db share %v", db.SharePct)
	}
	cache := r.Metrics[2]
	if cache.Name != "cache" || cache.Dur.Count != 0 || cache.Desc["hit"] != 75 || cache.Desc["miss"] != 25 {
		t.Fatalf("cache %+v", cache)
	}

	// A total metric is the total, and is listed last.
	b := newServerTimingAcc()
	b.record(parseServerTiming([]string{"total;dur=100, db;dur=60"}, nil))
	r = b.report()
	if r.TotalFrom != "total" || r.Metrics[0].Name != "db" || r.Metrics[0].SharePct != 60 || r.Metrics[1].Name != "total" || r.Metrics[1].P99SharePct != 0 {
		t.Fatalf("total report %+v", r)
	}
	if (*serverTimingAcc)(nil).report() != nil || newServerTimingAcc().report() != nil {
		t.Fatal("no responses should give no report")
	}
}

func TestServerTimingCapsNames(t *testing.T) {
	a := newServerTimingAcc()
	for i := range 40 {
		a.record([]stEntry{{name: fmt.Sprintf("m%d", i), dur: 1, hasDur: true}})
	}
	r := a.report()
	if len(r.Metrics) != stMaxNames || r.Dropped != 40-stMaxNames {
		t.Fatalf("%d names, %d dropped", len(r.Metrics), r.Dropped)
	}
	m := newServerTimingAcc()
	for i := range 20 {
		m.record([]stEntry{{name: "c", desc: fmt.Sprintf("d%d", i)}})
	}
	if d := m.report().Metrics[0].Desc; len(d) != stMaxDescs+1 || d["other"] != 20-stMaxDescs {
		t.Fatalf("descs %v", d)
	}
}

// A run against a server that sends Server-Timing reports it, and the
// partial of a distributed run carries it exactly.
func TestServerTimingEngine(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1)%2 == 0 {
			w.Header().Set("Server-Timing", `db;dur=30, cache;desc=hit`)
			w.Header().Add("Server-Timing", `app;dur=10`)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	e := NewEngine("st", models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5}, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.Wait()
	fr := e.FinalResult()
	st := fr.ServerTiming
	if st == nil || st.Responses == 0 || st.Responses > fr.Metrics.TotalRequests {
		t.Fatalf("server timing %+v of %d requests", st, fr.Metrics.TotalRequests)
	}
	if st.Metrics[0].Name != "db" || st.Metrics[0].SharePct != 75 || st.Total.P50 != 40 {
		t.Fatalf("metrics %+v total %+v", st.Metrics, st.Total)
	}
	p := e.Partial()
	merged, err := MergePartials(models.Test{ID: "m", Config: e.Config()}, []*Partial{p, p})
	if err != nil {
		t.Fatal(err)
	}
	if merged.ServerTiming.Responses != 2*st.Responses || merged.ServerTiming.Metrics[0].Dur.P99 != st.Metrics[0].Dur.P99 {
		t.Fatalf("merged %+v", merged.ServerTiming)
	}
	bad := *p.ServerTiming
	bad.Metrics = []PartialServerTimingName{{Name: "bad name"}}
	if _, err := MergePartials(models.Test{ID: "m", Config: e.Config()}, []*Partial{{ServerTiming: &bad}}); err == nil {
		t.Fatal("a bad metric name should be refused")
	}

	// No header: no report.
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer plain.Close()
	if fr := runEngine(t, models.TestConfig{URL: plain.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5}); fr.ServerTiming != nil {
		t.Fatalf("server timing without the header: %+v", fr.ServerTiming)
	}
}
