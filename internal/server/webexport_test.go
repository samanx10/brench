package server

import (
	"encoding/json"
	"testing"
)

// The report's Share or download menu: a saved run downloads by GET from its
// id, a result the server does not hold (the sample, an opened file) posts
// itself to /api/csv and /api/report.html; CSV is off without windows; steps
// only for scenario runs. History's "Open a file" tells the kinds apart.
func TestWebExportMenu(t *testing.T) {
	got := runWebModule(t, `
const r = await import('./js/report.js');
const n = await import('./js/normalize.js');
const h = await import('./js/history.js');
const fx = fixture('report-v2');
const v = n.normalize(fx);
const pick = (items) => Object.fromEntries(items.map((i) => [i.id, { href: i.href || '', post: i.post ? i.post.url : '', off: i.off || '', file: i.file || '' }]));
const empty = n.normalize({ ...fx, intervals: [], steps: [] });
process.stdout.write(JSON.stringify({
  served: pick(r.exportItems(v, true)),
  opened: pick(r.exportItems(v, false)),
  empty: pick(r.exportItems(empty, false)),
  kinds: [h.resultKind(fx), h.resultKind(fixture('compare')), h.resultKind(fixture('llm')), h.resultKind({ hello: 1 }), h.resultKind(null)],
  id: v.id,
}));`)
	type item struct{ Href, Post, Off, File string }
	var r struct {
		Served, Opened, Empty map[string]item
		Kinds                 []string
		ID                    string
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if r.Served["html"].Href != "/api/tests/"+r.ID+"/report.html?download=1" || r.Served["csv"].Href != "/api/tests/"+r.ID+"/csv?kind=windows" || r.Served["csv"].Post != "" {
		t.Errorf("served: %+v", r.Served)
	}
	if r.Opened["html"].Href != "" || r.Opened["html"].Post != "/api/report.html?download=1" || r.Opened["csv"].Post != "/api/csv?kind=windows" {
		t.Errorf("opened: %+v", r.Opened)
	}
	if _, ok := r.Opened["steps"]; ok != (r.Served["steps"] != item{}) {
		t.Errorf("steps offered differently for served and opened runs")
	}
	if r.Empty["csv"].Off == "" || r.Empty["json"].Off != "" {
		t.Errorf("a run without windows: %+v", r.Empty)
	}
	if _, ok := r.Empty["steps"]; ok {
		t.Error("steps CSV offered for a run without steps")
	}
	if r.Served["md"] != (item{}) || r.Served["json"].File == "" {
		t.Errorf("md/json are page actions: %+v", r.Served)
	}
	want := []string{"run", "compare", "llm", "", ""}
	for i := range want {
		if r.Kinds[i] != want[i] {
			t.Errorf("resultKind = %v, want %v", r.Kinds, want)
			break
		}
	}
}

// The comparison and LLM reports get the same menu: both offer their HTML
// report and CSV by GET when the server holds them and by POST otherwise
// (a comparison also Markdown, JSON, a rounds CSV and "What next"; images
// join when the server draws them).
func TestWebExportMenuCompareAndLLM(t *testing.T) {
	got := runWebModule(t, `
globalThis.MutationObserver = class { observe() {} disconnect() {} };
const c = await import('./js/compare.js');
const l = await import('./js/llm.js');
const cmp = fixture('compare');
const llm = fixture('llm');
const ids = (items) => items.map((i) => i.id + (i.href ? ':get' : i.post ? ':post' : '') + (i.off ? ':off' : '')).join(',');
const tie = { ...cmp, winner: '', config: { ...cmp.config, rounds: 3 } };
const won = { ...cmp, winner: 'b' };
process.stdout.write(JSON.stringify({
  cmp: ids(c.cmpExportItems(cmp, true)),
  cmpOpened: ids(c.cmpExportItems(cmp, false)),
  cmpEmpty: ids(c.cmpExportItems({ ...cmp, metrics: [], a: { ...cmp.a, rounds: [] }, b: { ...cmp.b, rounds: [] } }, false)),
  cmpHref: c.cmpExportItems({ ...cmp, id: 'cmp-1' }, true).map((i) => i.href).filter(Boolean).join(' '),
  cmpFile: c.cmpExportItems({ ...cmp, name: 'node vs rust' }, true)[0].file,
  llmServed: ids(l.llmExportItems(llm, true)),
  llmOpened: ids(l.llmExportItems(llm, false)),
  llmEmpty: ids(l.llmExportItems({ ...llm, levels: [] }, false)),
  llmHref: l.llmExportItems({ ...llm, id: 'llm-1' }, true)[0].href,
  tie: c.compareNext(tie).map((n) => n.id + (n.patch && n.patch.rounds ? '=' + n.patch.rounds : '')).join(','),
  won: c.compareNext(won).map((n) => n.id + (n.side ? '=' + n.side : '')).join(','),
  seqMax: c.compareNext({ ...tie, sequential: { stopped: 'max-rounds', maxRounds: 30 } }).map((n) => n.id + (n.patch && n.patch.maxRounds ? '=' + n.patch.maxRounds : '')).join(','),
  seqEq: c.compareNext({ ...tie, sequential: { stopped: 'equivalent', maxRounds: 30 } }).map((n) => n.id).join(','),
}));`)
	var r map[string]string
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	want := map[string]string{
		"cmp":       "html:get,md,json,csv:get,rounds:get",
		"cmpOpened": "html:post,md,json,csv:post,rounds:post",
		"cmpEmpty":  "html:post,md,json,csv:post:off,rounds:post:off",
		"cmpHref":   "/api/compare/cmp-1/report.html?download=1 /api/compare/cmp-1/csv?kind=metrics /api/compare/cmp-1/csv?kind=rounds",
		"cmpFile":   "brench-vs-node-vs-rust.html",
		"llmServed": "html:get,json,csv:get",
		"llmOpened": "html:post,json,csv:post",
		"llmEmpty":  "html:post,json,csv:post:off",
		"llmHref":   "/api/llm/llm-1/report.html?download=1",
		"tie":       "more=6,load",
		"won":       "again,load=b",
		"seqMax":    "more=60,load",
		"seqEq":     "again,load",
	}
	for k, w := range want {
		if r[k] != w {
			t.Errorf("%s = %q, want %q", k, r[k], w)
		}
	}
}
