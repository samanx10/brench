package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/models"
)

// The web form's "Save setup" (config.js saveProfile) shows the server's
// refusal and keeps nothing in the browser when /api/profiles says no (the
// 200-setup limit here); a saved setup is kept locally too; only an
// unreachable server keeps it in the browser alone.
func TestWebSaveProfileShowsRefusal(t *testing.T) {
	cfg := config.Default()
	cfg.Limits = models.DefaultLimits()
	cfg.StorePath = filepath.Join(t.TempDir(), "runs.json")
	s := NewWithConfig(cfg, nil)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	out := runWebModule(t, `
const c = await import('./js/config.js');
const mem = () => { const m = {}; return { getItem: (k) => m[k] ?? null, setItem: (k, v) => { m[k] = String(v); }, m }; };
const base = `+"`"+srv.URL+"`"+`;
const viaServer = (url, opts) => fetch(base + url, opts);
const out = {};
let st = mem();
out.first = await c.saveProfile('smoke', { url: 'https://example.com/' }, { fetch: viaServer, storage: st });
out.firstLocal = JSON.parse(st.getItem('profiles') || '[]').map((p) => p.name);
for (let i = 1; i < 200; i++) await viaServer('/api/profiles', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: 'p' + i, config: {} }) });
st = mem();
out.refused = await c.saveProfile('one too many', { url: 'https://example.com/' }, { fetch: viaServer, storage: st });
out.refusedLocal = st.getItem('profiles');
out.again = await c.saveProfile('smoke', { url: 'https://example.com/v2' }, { fetch: viaServer, storage: st }); // replacing one is fine
st = mem();
out.offline = await c.saveProfile('offline', {}, { fetch: () => Promise.reject(new Error('down')), storage: st });
out.offlineLocal = JSON.parse(st.getItem('profiles') || '[]').map((p) => p.name);
out.badName = await c.saveProfile('', {}, { fetch: viaServer, storage: mem() });
console.log(JSON.stringify(out));`)
	type res struct {
		OK, Local bool
		Message   string
	}
	var got struct {
		First, Refused, Again, Offline, BadName res
		FirstLocal, OfflineLocal                []string
		RefusedLocal                            *string
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !got.First.OK || got.First.Local || got.First.Message != `Saved "smoke"` || fmt.Sprint(got.FirstLocal) != "[smoke]" {
		t.Errorf("first save: %+v %v", got.First, got.FirstLocal)
	}
	if got.Refused.OK || got.Refused.Message != "Not saved: 200 saved setups already: delete one first." || got.RefusedLocal != nil {
		t.Errorf("refused save: %+v local=%v", got.Refused, got.RefusedLocal)
	}
	if !got.Again.OK {
		t.Errorf("replacing a saved setup at the limit: %+v", got.Again)
	}
	if !got.Offline.OK || !got.Offline.Local || !strings.Contains(got.Offline.Message, "this browser only") || fmt.Sprint(got.OfflineLocal) != "[offline]" {
		t.Errorf("offline save: %+v %v", got.Offline, got.OfflineLocal)
	}
	if got.BadName.OK || got.BadName.Message != "Not saved: name required." {
		t.Errorf("empty name: %+v", got.BadName)
	}
}
