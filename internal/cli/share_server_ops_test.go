package cli

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newOpsServer(t *testing.T, c shareServerConfig) (*httptest.Server, *shareServer, *fakeClock) {
	t.Helper()
	if c.Dir == "" {
		c.Dir = t.TempDir()
	}
	if c.MaxUpload == 0 {
		c.MaxUpload = defaultShareMaxBody
	}
	if c.PerMin == 0 {
		c.PerMin = 1000
	}
	clk := &fakeClock{t: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	if c.Now == nil {
		c.Now = clk.now
	}
	ss, err := newShareServerConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ss.handler())
	t.Cleanup(srv.Close)
	return srv, ss, clk
}

func runFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(renderTestdata, "run-constant.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func status(t *testing.T, method, url string, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b bytes.Buffer
	_, _ = b.ReadFrom(resp.Body)
	return resp, b.Bytes()
}

func TestShareServerExpiry(t *testing.T) {
	srv, ss, clk := newOpsServer(t, shareServerConfig{MaxAge: 2 * time.Hour})
	body := runFixture(t)

	r, short := postShare(t, srv.URL, body, "") // no choice: the max age
	if r.StatusCode != 201 || short.ExpiresAt != "2026-12-25T14:00:00Z" {
		t.Fatalf("default expiry: %s %+v", r.Status, short)
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/share?expires=1h", bytes.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var one shareResponse
	_ = json.NewDecoder(resp.Body).Decode(&one)
	resp.Body.Close()
	if one.ExpiresAt != "2026-12-25T13:00:00Z" {
		t.Fatalf("1h expiry: %+v", one)
	}
	// Longer than the server max: capped. Too short: refused.
	for q, want := range map[string]int{"?expires=30d": 201, "?expires=never": 201, "?expires=30s": 400, "?expires=soon": 400} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/share"+q, bytes.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var sr shareResponse
		_ = json.NewDecoder(resp.Body).Decode(&sr)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d, want %d", q, resp.StatusCode, want)
		}
		if want == 201 && sr.ExpiresAt != "2026-12-25T14:00:00Z" {
			t.Errorf("%s: expires %s, want the 2h cap", q, sr.ExpiresAt)
		}
	}
	// Fetch the 1h one to fill the PNG cache.
	if r, _ := get(t, one.URL+"/og.png"); r.StatusCode != 200 {
		t.Fatal(r.Status)
	}
	clk.add(61 * time.Minute)
	// Expired: gone at once (even before a sweep), with all its files.
	if r, _ := get(t, one.URL); r.StatusCode != 404 {
		t.Errorf("expired report: %s", r.Status)
	}
	if left, _ := filepath.Glob(filepath.Join(ss.dir, one.ID+"*")); len(left) != 0 {
		t.Errorf("files left after expiry: %v", left)
	}
	if left, _ := filepath.Glob(filepath.Join(ss.cacheDir(), one.ID+"*")); len(left) != 0 {
		t.Errorf("cache left after expiry: %v", left)
	}
	if r, _ := get(t, short.URL); r.StatusCode != 200 {
		t.Errorf("unexpired report: %s", r.Status)
	}
	// The sweeper removes the rest once the max age passes.
	clk.add(time.Hour)
	if n := ss.sweep(); n != 3 {
		t.Errorf("sweep removed %d, want 3", n)
	}
	if ss.count() != 0 {
		t.Errorf("%d reports left", ss.count())
	}
}

func TestShareServerLegacyReportsAndRestart(t *testing.T) {
	dir := t.TempDir()
	srv, _, _ := newOpsServer(t, shareServerConfig{Dir: dir})
	_, sr := postShare(t, srv.URL, runFixture(t), "")
	if sr.ExpiresAt != "" {
		t.Fatalf("max-age 0 should mean never, got %s", sr.ExpiresAt)
	}
	// A Sprint 6 report: no .meta file, old modification time.
	os.Remove(filepath.Join(dir, sr.ID+".meta"))
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(dir, sr.ID+".json"), old, old); err != nil {
		t.Fatal(err)
	}
	// A stale cache file from another renderer version, and one for a report that is gone.
	_ = os.MkdirAll(filepath.Join(dir, "cache"), 0o700)
	stale := filepath.Join(dir, "cache", sr.ID+".og.dark.r0.png")
	orphan := filepath.Join(dir, "cache", "AAAAAAAAAAAAAAAAAAAAAA.og.dark.r1.png")
	_ = os.WriteFile(stale, []byte("x"), 0o600)
	_ = os.WriteFile(orphan, []byte("x"), 0o600)

	// Restart with a 90 day max age: the old report is past it.
	_, ss2, _ := newOpsServer(t, shareServerConfig{Dir: dir, MaxAge: 90 * 24 * time.Hour})
	if ss2.count() != 1 {
		t.Fatalf("index has %d reports", ss2.count())
	}
	if _, err := os.Stat(filepath.Join(dir, sr.ID+".meta")); err != nil {
		t.Error("meta not rebuilt for a legacy report")
	}
	for _, p := range []string{stale, orphan} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s not cleaned", filepath.Base(p))
		}
	}
	if n := ss2.sweep(); n != 1 || ss2.count() != 0 {
		t.Errorf("legacy report past max age: swept %d, left %d", n, ss2.count())
	}
}

func TestShareServerQuotas(t *testing.T) {
	srv, ss, clk := newOpsServer(t, shareServerConfig{MaxReports: 2})
	body := runFixture(t)
	var ids []string
	for range 3 {
		_, sr := postShare(t, srv.URL, body, "")
		ids = append(ids, sr.ID)
		clk.add(time.Second)
	}
	if r, _ := get(t, srv.URL+"/r/"+ids[0]); r.StatusCode != 404 {
		t.Errorf("oldest not evicted: %s", r.Status)
	}
	for _, id := range ids[1:] {
		if r, _ := get(t, srv.URL+"/r/"+id); r.StatusCode != 200 {
			t.Errorf("%s evicted: %s", id, r.Status)
		}
	}
	if ss.count() != 2 {
		t.Errorf("count %d", ss.count())
	}

	// Byte quota: room for two stored copies, not three.
	srv2, ss2, clk2 := newOpsServer(t, shareServerConfig{})
	_, first := postShare(t, srv2.URL, body, "")
	size := ss2.idx.m[first.ID].Size
	ss2.maxTotal = size*2 + size/2
	clk2.add(time.Second)
	_, second := postShare(t, srv2.URL, body, "")
	clk2.add(time.Second)
	_, third := postShare(t, srv2.URL, body, "")
	if _, ok := ss2.live(first.ID); ok {
		t.Error("byte quota: oldest kept")
	}
	for _, id := range []string{second.ID, third.ID} {
		if _, ok := ss2.live(id); !ok {
			t.Error("byte quota evicted a newer report")
		}
	}
	if ss2.idx.total != 2*size {
		t.Errorf("total %d, want %d", ss2.idx.total, 2*size)
	}
}

const testAdmin = "admin-token-0123456789"

func TestShareServerAdmin(t *testing.T) {
	srv, _, clk := newOpsServer(t, shareServerConfig{AdminToken: testAdmin, Token: "up", MaxAge: 24 * time.Hour})
	body := runFixture(t)
	var ups []shareResponse
	for range 3 {
		_, sr := postShare(t, srv.URL, body, "up")
		ups = append(ups, sr)
		clk.add(time.Minute)
	}
	auth := map[string]string{"Authorization": "Bearer " + testAdmin}
	if r, _ := status(t, "GET", srv.URL+"/api/admin/reports", nil); r.StatusCode != 401 {
		t.Errorf("no token: %s", r.Status)
	}
	for _, bad := range []string{"Bearer up", "Bearer " + testAdmin + "x", testAdmin} {
		if r, _ := status(t, "GET", srv.URL+"/api/admin/reports", map[string]string{"Authorization": bad}); r.StatusCode != 401 {
			t.Errorf("%q: %s", bad, r.Status)
		}
	}
	r, b := status(t, "GET", srv.URL+"/api/admin/reports?limit=2", auth)
	if r.StatusCode != 200 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("list: %s %s", r.Status, b)
	}
	for _, up := range ups {
		if bytes.Contains(b, []byte(up.DeleteToken)) {
			t.Error("list leaks a delete token")
		}
	}
	var l adminList
	if err := json.Unmarshal(b, &l); err != nil {
		t.Fatal(err)
	}
	if l.Total != 3 || len(l.Reports) != 2 || l.Next != "2" || l.Reports[0].ID != ups[2].ID {
		t.Fatalf("page 1: %+v", l)
	}
	row := l.Reports[0]
	if row.Kind != "run" || row.Size <= 0 || row.Created != "2026-12-25T12:02:00Z" || row.Expires != "2026-12-26T12:02:00Z" || row.URL != ups[2].URL {
		t.Errorf("row: %+v", row)
	}
	var raw struct{ Reports []map[string]any }
	_ = json.Unmarshal(b, &raw)
	for k := range raw.Reports[0] {
		switch k {
		case "id", "kind", "created", "size", "expires", "url":
		default:
			t.Errorf("unexpected field %q in admin list", k)
		}
	}
	_, b = status(t, "GET", srv.URL+"/api/admin/reports?limit=2&cursor=2", auth)
	var l2 adminList
	_ = json.Unmarshal(b, &l2)
	if len(l2.Reports) != 1 || l2.Next != "" || l2.Reports[0].ID != ups[0].ID {
		t.Errorf("page 2: %+v", l2)
	}
	for _, q := range []string{"?limit=0", "?limit=501", "?cursor=-1", "?cursor=x"} {
		if r, _ := status(t, "GET", srv.URL+"/api/admin/reports"+q, auth); r.StatusCode != 400 {
			t.Errorf("%s: %s", q, r.Status)
		}
	}
	// Delete: wrong token refused, admin token works, then 404.
	if r, _ := status(t, "DELETE", srv.URL+"/api/admin/reports/"+ups[1].ID, map[string]string{"Authorization": "Bearer up"}); r.StatusCode != 401 {
		t.Errorf("delete with upload token: %s", r.Status)
	}
	if r, _ := status(t, "DELETE", srv.URL+"/api/admin/reports/"+ups[1].ID, auth); r.StatusCode != 204 {
		t.Errorf("admin delete: %s", r.Status)
	}
	if r, _ := get(t, ups[1].URL); r.StatusCode != 404 {
		t.Errorf("after admin delete: %s", r.Status)
	}
	if r, _ := status(t, "DELETE", srv.URL+"/api/admin/reports/"+ups[1].ID, auth); r.StatusCode != 404 {
		t.Errorf("second admin delete: %s", r.Status)
	}

	// CLI: --list and --admin-delete.
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"share", "--list", "--server", srv.URL, "--admin-token", testAdmin}); code != ExitOK {
		t.Fatalf("--list: %s", errb)
	}
	if !strings.Contains(out.String(), ups[0].ID) || !strings.Contains(out.String(), "2 reports") || strings.Contains(out.String(), ups[1].ID) {
		t.Errorf("--list output:\n%s", out)
	}
	a, out, errb, _ = testApp(t)
	if code := a.Main([]string{"share", "--admin-delete", ups[0].URL, "--admin-token", testAdmin}); code != ExitOK || !strings.Contains(out.String(), "deleted") {
		t.Fatalf("--admin-delete: %s %s", out, errb)
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"share", "--list", "--server", srv.URL, "--admin-token", "wrong-wrong-wrong"}); code != ExitRunFailed || !strings.Contains(errb.String(), "admin token") {
		t.Errorf("--list wrong token: %d %s", code, errb)
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"share", "--list", "--server", srv.URL}); code != ExitUsage {
		t.Errorf("--list without token: %d %s", code, errb)
	}
}

func TestShareServerAdminOffByDefault(t *testing.T) {
	srv, _, _ := newOpsServer(t, shareServerConfig{})
	if r, _ := status(t, "GET", srv.URL+"/api/admin/reports", map[string]string{"Authorization": "Bearer "}); r.StatusCode != 404 {
		t.Errorf("admin API without --admin-token: %s", r.Status)
	}
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"share", "--list", "--server", srv.URL, "--admin-token", testAdmin}); code != ExitRunFailed || !strings.Contains(errb.String(), "--admin-token?") {
		t.Errorf("--list against no admin: %d %s", code, errb)
	}
}

func TestShareServerFlagChecks(t *testing.T) {
	for _, args := range [][]string{
		{"--max-age", "soon"},
		{"--max-age", "30s"},
		{"--max-reports", "-1"},
		{"--max-total-bytes", "100"},
		{"--admin-token", "short"},
		{"--admin-token", testAdmin, "--token", testAdmin},
		{"--trusted-proxies", "10.0.0.0/8,nope"},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(append([]string{"share-server", "--data", t.TempDir()}, args...)); code != ExitUsage {
			t.Errorf("%v: exit %d %s", args, code, errb)
		}
	}
	for in, want := range map[string]time.Duration{"90d": 90 * 24 * time.Hour, "12h": 12 * time.Hour, "0": 0, "never": 0, "1h30m": 90 * time.Minute} {
		if got, err := parseShareDuration(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
}

func TestShareClientIP(t *testing.T) {
	mk := func(proxies string) *shareServer {
		p, err := parseTrustedProxies(proxies)
		if err != nil {
			t.Fatal(err)
		}
		return &shareServer{proxies: p}
	}
	req := func(remote string, xff []string, realIP string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		for _, v := range xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if realIP != "" {
			r.Header.Set("X-Real-IP", realIP)
		}
		return r
	}
	cases := []struct {
		name, proxies, remote string
		xff                   []string
		realIP, want          string
	}{
		{"no proxies: headers ignored", "", "203.0.113.9:5000", []string{"1.2.3.4"}, "5.6.7.8", "203.0.113.9"},
		{"untrusted peer cannot spoof", "10.0.0.0/8", "203.0.113.9:5000", []string{"1.2.3.4"}, "5.6.7.8", "203.0.113.9"},
		{"trusted proxy, one hop", "10.0.0.0/8", "10.0.0.2:443", []string{"198.51.100.7"}, "", "198.51.100.7"},
		{"client-forged left entries skipped", "10.0.0.0/8", "10.0.0.2:443", []string{"1.1.1.1, 2.2.2.2, 198.51.100.7"}, "", "198.51.100.7"},
		{"two trusted hops", "10.0.0.0/8,127.0.0.1", "127.0.0.1:9", []string{"9.9.9.9, 198.51.100.7, 10.1.2.3"}, "", "198.51.100.7"},
		{"split across headers", "10.0.0.0/8", "10.0.0.2:443", []string{"6.6.6.6", "198.51.100.7, 10.0.0.9"}, "", "198.51.100.7"},
		{"X-Real-IP without XFF", "10.0.0.0/8", "10.0.0.2:443", nil, "198.51.100.8", "198.51.100.8"},
		{"XFF wins over X-Real-IP", "10.0.0.0/8", "10.0.0.2:443", []string{"198.51.100.7"}, "6.6.6.6", "198.51.100.7"},
		{"garbage stops at last trusted", "10.0.0.0/8", "10.0.0.2:443", []string{"evil, <script>"}, "", "10.0.0.2"},
		{"garbage X-Real-IP ignored", "10.0.0.0/8", "10.0.0.2:443", nil, "not-an-ip", "10.0.0.2"},
		{"hop with port", "10.0.0.0/8", "10.0.0.2:443", []string{"198.51.100.7:1234"}, "", "198.51.100.7"},
		{"IPv6 and mapped", "::1,10.0.0.0/8", "[::ffff:10.0.0.2]:443", []string{"[2001:db8::5]:80"}, "", "2001:db8::5"},
		{"all hops trusted", "10.0.0.0/8", "10.0.0.2:443", []string{"10.0.0.7"}, "", "10.0.0.7"},
	}
	for _, c := range cases {
		if got := mk(c.proxies).clientIP(req(c.remote, c.xff, c.realIP)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	if p, _ := parseTrustedProxies(" 127.0.0.1 , 10.1.2.3/8 "); len(p) != 2 || p[1] != netip.MustParsePrefix("10.0.0.0/8") {
		t.Errorf("parse: %v", p)
	}
}

// Spoofing end to end: without trusted proxies, rotating X-Forwarded-For
// does not escape the rate limit; with the test client as a trusted proxy,
// distinct forwarded clients get distinct buckets.
func TestShareRateLimitSpoofing(t *testing.T) {
	body := []byte(`{"hello":"world"}`) // 400 after the limiter, cheap
	post := func(url, xff string) int {
		req, _ := http.NewRequest(http.MethodPost, url+"/api/share", bytes.NewReader(body))
		req.Header.Set("X-Forwarded-For", xff)
		req.Header.Set("X-Real-IP", xff)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	srv, _, _ := newOpsServer(t, shareServerConfig{PerMin: 2})
	codes := []int{post(srv.URL, "1.1.1.1"), post(srv.URL, "2.2.2.2"), post(srv.URL, "3.3.3.3")}
	if codes[2] != http.StatusTooManyRequests {
		t.Errorf("untrusted XFF escaped the limit: %v", codes)
	}
	p, _ := parseTrustedProxies("127.0.0.1,::1")
	srv2, _, _ := newOpsServer(t, shareServerConfig{PerMin: 2, Proxies: p})
	for _, ip := range []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"} {
		if c := post(srv2.URL, ip); c != http.StatusBadRequest {
			t.Errorf("trusted proxy, client %s: %d", ip, c)
		}
	}
	// Same real client forging a new left-most entry each time: one bucket.
	got := []int{post(srv2.URL, "7.7.7.1, 9.9.9.9"), post(srv2.URL, "7.7.7.2, 9.9.9.9"), post(srv2.URL, "7.7.7.3, 9.9.9.9")}
	if got[2] != http.StatusTooManyRequests {
		t.Errorf("forged left entries escaped the limit: %v", got)
	}
}

func TestShareServerPNGCacheAndETag(t *testing.T) {
	srv, ss, _ := newOpsServer(t, shareServerConfig{})
	_, sr := postShare(t, srv.URL, runFixture(t), "")

	timed := func(path string, hdr map[string]string) (*http.Response, []byte, time.Duration) {
		start := time.Now()
		r, b := status(t, "GET", sr.URL+path, hdr)
		return r, b, time.Since(start)
	}
	r1, cold, coldT := timed("/poster.png", nil)
	r2, warm, warmT := timed("/poster.png", nil)
	if r1.Header.Get("X-Cache") != "miss" || r2.Header.Get("X-Cache") != "hit" || !bytes.Equal(cold, warm) {
		t.Fatalf("cache: %s/%s, equal=%v", r1.Header.Get("X-Cache"), r2.Header.Get("X-Cache"), bytes.Equal(cold, warm))
	}
	t.Logf("poster.png cold %v, warm %v", coldT, warmT)
	etag := r1.Header.Get("ETag")
	if etag == "" || etag != r2.Header.Get("ETag") || !strings.HasPrefix(etag, `"r`) {
		t.Fatalf("etag %q / %q", etag, r2.Header.Get("ETag"))
	}
	for _, inm := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		if r, b, _ := timed("/poster.png", map[string]string{"If-None-Match": inm}); r.StatusCode != 304 || len(b) != 0 {
			t.Errorf("If-None-Match %s: %s", inm, r.Status)
		}
	}
	if r, _, _ := timed("/poster.png", map[string]string{"If-None-Match": `"other"`}); r.StatusCode != 200 {
		t.Errorf("non-matching If-None-Match: %s", r.Status)
	}
	// Theme is part of the key and the ETag.
	rl, _, _ := timed("/poster.png?theme=light", nil)
	if rl.Header.Get("X-Cache") != "miss" || rl.Header.Get("ETag") == etag {
		t.Errorf("light theme shares the dark entry")
	}
	// SVGs carry an ETag too; badge.png is a real PNG.
	if r, _, _ := timed("/og.svg", nil); r.Header.Get("ETag") == "" {
		t.Error("svg without ETag")
	}
	rb, bb, _ := timed("/badge.png", nil)
	if rb.StatusCode != 200 || rb.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("badge.png: %s", rb.Status)
	}
	if img, err := png.Decode(bytes.NewReader(bb)); err != nil || img.Bounds().Dy() != 40 {
		t.Errorf("badge.png decode: %v", err)
	}
	for _, p := range []string{"/badge.gif", "/og.svg.png", "/x.png"} {
		if r, _, _ := timed(p, nil); r.StatusCode != 404 {
			t.Errorf("%s: %s", p, r.Status)
		}
	}
	files, _ := filepath.Glob(filepath.Join(ss.cacheDir(), sr.ID+".*.png"))
	if len(files) != 3 {
		t.Errorf("cache files %v", files)
	}
	// Delete invalidates the cache.
	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/share/"+sr.ID, nil)
	req.Header.Set(deleteTokenHeader, sr.DeleteToken)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 204 {
		t.Fatalf("delete: %v", err)
	}
	if files, _ := filepath.Glob(filepath.Join(ss.cacheDir(), sr.ID+".*")); len(files) != 0 {
		t.Errorf("cache after delete: %v", files)
	}
	if r, _, _ := timed("/poster.png", map[string]string{"If-None-Match": etag}); r.StatusCode != 404 {
		t.Errorf("deleted report answers If-None-Match: %s", r.Status)
	}
}

func BenchmarkSharePosterPNG(b *testing.B) {
	dir := b.TempDir()
	ss, err := newShareServerConfig(shareServerConfig{Dir: dir, MaxUpload: defaultShareMaxBody, PerMin: 100000})
	if err != nil {
		b.Fatal(err)
	}
	h := ss.handler()
	data, _ := os.ReadFile(filepath.Join(renderTestdata, "run-constant.json"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/share", bytes.NewReader(data)))
	var sr shareResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &sr)
	for _, mode := range []string{"cold", "warm"} {
		b.Run(mode, func(b *testing.B) {
			for b.Loop() {
				if mode == "cold" {
					ss.dropCache(sr.ID)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest("GET", "/r/"+sr.ID+"/poster.png", nil))
				if rec.Code != 200 {
					b.Fatal(rec.Code)
				}
			}
		})
	}
}

func TestShareCLIExpires(t *testing.T) {
	srv, _, _ := newOpsServer(t, shareServerConfig{MaxAge: 48 * time.Hour})
	in := filepath.Join(t.TempDir(), "run.json")
	if err := os.WriteFile(in, runFixture(t), 0o600); err != nil {
		t.Fatal(err)
	}
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"share", in, "--server", srv.URL, "--expires", "1d"}); code != ExitOK {
		t.Fatalf("share --expires: %s", errb)
	}
	if !strings.Contains(out.String(), "expires: 2026-12-26T12:00:00Z") {
		t.Errorf("output:\n%s", out)
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"share", in, "--server", srv.URL, "--expires", "soon"}); code != ExitUsage {
		t.Errorf("bad --expires: %d %s", code, errb)
	}
}
