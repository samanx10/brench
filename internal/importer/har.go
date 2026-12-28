package importer

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/textenc"
)

// HAROptions controls a HAR import.
type HAROptions struct {
	Weighted      bool     // one step picked per iteration, weighted by how often it was seen
	IncludeHosts  []string // keep only these hosts (and their subdomains); empty = all
	KeepStatic    bool     // keep images, CSS, scripts, fonts and media
	NoDedupe      bool     // sequence mode: keep repeated identical requests
	NoThinkTime   bool     // sequence mode: no pauses between steps
	MaxBodyBytes  int      // skip requests with larger bodies (0 = 1 MiB)
	MaxSteps      int      // 0 = MaxSteps
	KeepBrowserHd bool     // keep sec-ch-*, sec-fetch-* and similar browser-only headers
	NoCorrelate   bool     // replay recorded values as they are: no extract chaining, no cookie jar
	// KeepRedirects keeps a recorded 3xx and the request the browser made
	// to follow it as two steps. By default the follow-up is folded into
	// the 3xx step: the replay client follows the redirect itself, so
	// keeping both would send the follow-up twice.
	KeepRedirects bool
	// NoChecks leaves out the status check each step gets by default: the
	// status the recording got (the final one, after folded redirects), so
	// a replay that drifts from the recording shows up as failed checks.
	NoChecks bool
	// KeepPreflight keeps CORS preflights (OPTIONS with
	// Access-Control-Request-Method), which the browser sends on its own.
	KeepPreflight bool
	// KeepFailed keeps entries that got no response (status 0: blocked,
	// cancelled or failed in the browser).
	KeepFailed bool
	// KeepCached keeps entries the browser answered from its memory or
	// disk cache or a service worker, which never reached the server.
	KeepCached bool
}

// HARResult is a HAR import: the config, what was left out and the values
// chained between steps.
type HARResult struct {
	Config       models.TestConfig
	Skipped      []Skipped
	Correlations []Correlation
	Notes        []string
	// Checked is how many steps check the recorded status.
	Checked int
	// Suggestions name values in the requests that look made by the server
	// (ids, tokens) but that no recorded response holds, so they were not
	// chained: each says where it is and what to do.
	Suggestions []string
}

// Skipped is a request or operation an import left out, with the reason.
type Skipped struct {
	What, Why string
}

type harFile struct {
	Log struct {
		Entries []harEntry `json:"entries"`
	} `json:"log"`
}

type harEntry struct {
	StartedDateTime string  `json:"startedDateTime"`
	Time            float64 `json:"time"`
	ResourceType    string  `json:"_resourceType"`
	FromCache       string  `json:"_fromCache"` // Chrome: "memory" or "disk"
	Request         struct {
		Method   string   `json:"method"`
		URL      string   `json:"url"`
		Headers  []harNV  `json:"headers"`
		PostData *harPost `json:"postData"`
	} `json:"request"`
	Response harResponse `json:"response"`
}

type harNV struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type harPost struct {
	MimeType string     `json:"mimeType"`
	Text     string     `json:"text"`
	Params   []harParam `json:"params"`
}

type harParam struct {
	Name        string `json:"name"`
	Value       string `json:"value"`
	FileName    string `json:"fileName"`
	ContentType string `json:"contentType"`
}

var staticTypes = map[string]bool{
	"image": true, "stylesheet": true, "script": true, "font": true, "media": true,
	"manifest": true, "texttrack": true, "imageset": true,
}

var staticExt = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".ico": true,
	".webp": true, ".avif": true, ".bmp": true, ".css": true, ".js": true, ".mjs": true,
	".map": true, ".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
	".mp4": true, ".webm": true, ".mp3": true, ".ogg": true, ".wav": true,
}

// isStatic reports whether an entry is a page asset rather than an API call.
func isStatic(e harEntry, u *url.URL) bool {
	if staticTypes[strings.ToLower(e.ResourceType)] {
		return true
	}
	mt := strings.ToLower(e.Response.Content.MimeType)
	if strings.HasPrefix(mt, "image/") || strings.HasPrefix(mt, "font/") || strings.HasPrefix(mt, "video/") ||
		strings.HasPrefix(mt, "audio/") || strings.HasPrefix(mt, "text/css") || strings.Contains(mt, "javascript") {
		return true
	}
	return staticExt[strings.ToLower(path.Ext(u.Path))]
}

// browserOnly headers are added by the browser itself; a load test does not
// need them and they make configs noisy.
func browserOnly(name string) bool {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, ":") || strings.HasPrefix(n, "sec-ch-") || strings.HasPrefix(n, "sec-fetch-") {
		return true
	}
	switch n {
	case "host", "content-length", "connection", "priority", "upgrade-insecure-requests", "dnt",
		"sec-gpc", "keep-alive", "te", "transfer-encoding", "proxy-connection":
		return true
	}
	return false
}

func hostIncluded(host string, include []string) bool {
	if len(include) == 0 {
		return true
	}
	h := strings.ToLower(host)
	for _, inc := range include {
		inc = strings.ToLower(strings.TrimSpace(inc))
		if inc == "" {
			continue
		}
		if h == inc || strings.HasSuffix(h, "."+inc) {
			return true
		}
	}
	return false
}

type harStep struct {
	step          models.Step
	key           string
	start         time.Time
	end           time.Time
	count         int
	haveTimestamp bool
	resp          *harResponse   // the final response (after folded redirects)
	via           []*harResponse // the folded 3xx responses, in order
	redirect      string         // where the folded redirects ended, for the step name
}

// ImportHAR turns a browser HAR export into a scenario config: sequence mode
// (every request in order, with the pauses the browser made as think time)
// unless o.Weighted. Secrets are not touched here; call Secrets on the result.
func ImportHAR(data []byte, o HAROptions) (models.TestConfig, []Skipped, error) {
	r, err := ImportHARWith(data, o)
	return r.Config, r.Skipped, err
}

// ImportHARWith is ImportHAR with correlation: unless o.NoCorrelate, values
// a response produced and a later request sent back become extract rules and
// {{.Vars.<name>}} references (weighted mode: with the recorded value as the
// fallback), and cookies the responses set are left to a cookie jar
// (scenario cookies: true).
func ImportHARWith(data []byte, o HAROptions) (HARResult, error) {
	var res HARResult
	cfg, skipped, steps, notes, err := importHAR(data, o)
	res.Skipped, res.Notes = skipped, notes
	if err != nil {
		return res, err
	}
	if !o.NoCorrelate {
		resps := make([]*harResponse, len(steps))
		vias := make([][]*harResponse, len(steps))
		jar := false
		for i, s := range steps {
			resps[i] = s.resp
			if s.resp != nil && len(s.resp.setCookies()) > 0 {
				jar = true
			}
			vias[i] = s.via
			for _, v := range s.via {
				if len(v.setCookies()) > 0 {
					jar = true
				}
			}
		}
		res.Correlations = correlate(cfg.Scenario.Steps, resps, vias, jar)
		cfg.Scenario.Cookies = jar
		if !o.Weighted {
			// Sequence mode replays in order: the setter has always run.
			for i := range cfg.Scenario.Steps {
				cfg.Scenario.Steps[i].NeedsCookies = nil
			}
		}
		if o.Weighted && (len(res.Correlations) > 0 || jar) {
			res.Notes = append(res.Notes, "weighted mode picks steps at random: a chained value is the one the producing step last returned to that virtual user, and a step picked before that step has run waits (a ready step runs instead; the report counts it as skipped, not failed); cookies come from the jar, and values a step uses up (a spent CSRF token, a deleted item) can still fail when picked again: sequence mode replays a session in order")
		}
	}
	// A step that extracts reads its response body, which brench decodes
	// from gzip and deflate only: a server answering the recorded
	// "gzip, deflate, br, zstd" with br would leave nothing to extract.
	var narrowed []string
	for i := range cfg.Scenario.Steps {
		st := &cfg.Scenario.Steps[i]
		if len(st.Extract) == 0 {
			continue
		}
		for k, v := range st.Headers {
			if !strings.EqualFold(k, "accept-encoding") {
				continue
			}
			if nv, ok := decodableEncodings(v); ok {
				if nv == "" {
					delete(st.Headers, k)
				} else {
					st.Headers[k] = nv
				}
				narrowed = append(narrowed, st.Name)
			}
		}
	}
	if len(narrowed) > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("Accept-Encoding narrowed to gzip and deflate on %d step(s) that extract a value (brench cannot read br or zstd bodies): %s", len(narrowed), strings.Join(narrowed, "; ")))
	}
	for _, st := range cfg.Scenario.Steps {
		if len(st.Check) > 0 {
			res.Checked++
		}
	}
	if !o.NoCorrelate {
		res.Suggestions = unchainedValues(cfg.Scenario.Steps)
	}
	res.Config = cfg
	return res, nil
}

func importHAR(data []byte, o HAROptions) (cfg models.TestConfig, skipped []Skipped, steps []*harStep, notes []string, err error) {
	var hf harFile
	if err := json.Unmarshal(textenc.Decode(data), &hf); err != nil {
		return cfg, nil, nil, nil, fmt.Errorf("not a HAR file (want the JSON your browser's Network tab saves with \"Save all as HAR\"): %v", err)
	}
	if o.MaxBodyBytes <= 0 {
		o.MaxBodyBytes = 1 << 20
	}
	if o.MaxSteps <= 0 {
		o.MaxSteps = MaxSteps
	}
	seen := map[string]*harStep{}
	entries := hf.Log.Entries
	var follow []int // follow[i]: the entry that followed entry i's redirect, or -1
	if !o.KeepRedirects {
		follow = redirectFollowUps(entries)
	}
	dropped := make([]bool, len(entries)) // follow-ups folded into their redirect's step
	var folded []string
	for ei, e := range entries {
		if dropped[ei] {
			continue
		}
		what := e.Request.Method + " " + e.Request.URL
		u, err := url.Parse(e.Request.URL)
		if err == nil && u.Host != "" && (u.Scheme == "ws" || u.Scheme == "wss" || e.Response.Status == 101 || strings.EqualFold(e.ResourceType, "websocket")) {
			skipped = append(skipped, Skipped{shorten(what), "a WebSocket (load test it with brench ws)"})
			continue
		}
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			skipped = append(skipped, Skipped{shorten(what), "not an http(s) URL"})
			continue
		}
		if !hostIncluded(u.Hostname(), o.IncludeHosts) {
			continue // filtered on purpose; not worth listing
		}
		method := strings.ToUpper(e.Request.Method)
		if !o.KeepPreflight && method == "OPTIONS" && (hasHeader(e.Request.Headers, "access-control-request-method") || strings.EqualFold(e.ResourceType, "preflight")) {
			skipped = append(skipped, Skipped{shorten(what), "CORS preflight (the browser sends it, a load generator does not need to; --keep-preflight keeps it)"})
			continue
		}
		if !o.KeepStatic && isStatic(e, u) {
			continue
		}
		if why := unsent(e, o); why != "" {
			skipped = append(skipped, Skipped{shorten(what), why})
			continue
		}
		switch method {
		case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
		default:
			skipped = append(skipped, Skipped{shorten(what), "method " + method + " is not supported"})
			continue
		}
		body := ""
		var hs []Header
		for _, h := range e.Request.Headers {
			if !o.KeepBrowserHd && browserOnly(h.Name) {
				continue
			}
			if browserOnlyAlways(h.Name) {
				continue
			}
			hs = append(hs, Header(h))
		}
		headers := joinHeaders(hs)
		if pd := e.Request.PostData; pd != nil {
			body = pd.Text
			multipart := strings.HasPrefix(strings.ToLower(strings.TrimSpace(pd.MimeType)), "multipart/form-data")
			switch {
			case body != "" || len(pd.Params) == 0:
			case multipart:
				// Only the fields were exported: write them as multipart
				// again, with a boundary of our own in the Content-Type.
				parts := make([]formPart, len(pd.Params))
				files := false
				for i, p := range pd.Params {
					parts[i] = formPart{name: p.Name, value: p.Value, filename: p.FileName, ctype: p.ContentType, isFile: p.FileName != ""}
					files = files || (p.FileName != "" && p.Value == "")
				}
				var boundary string
				body, boundary = multipartBody(parts)
				for k := range headers {
					if strings.EqualFold(k, "content-type") {
						delete(headers, k)
					}
				}
				headers["Content-Type"] = "multipart/form-data; boundary=" + boundary
				if files {
					notes = append(notes, shorten(what)+": the HAR has no file contents, so its file parts are sent empty")
				}
			default:
				parts := make([]string, len(pd.Params))
				for i, p := range pd.Params { // in the order the browser sent them
					parts[i] = url.QueryEscape(p.Name) + "=" + url.QueryEscape(p.Value)
				}
				body = strings.Join(parts, "&")
			}
			if pd.MimeType != "" && !hasHeader(e.Request.Headers, "content-type") && (!multipart || body == pd.Text) {
				headers["Content-Type"] = pd.MimeType
			}
		}
		if len(body) > o.MaxBodyBytes {
			skipped = append(skipped, Skipped{shorten(what), fmt.Sprintf("body is %d bytes, over the %d-byte limit", len(body), o.MaxBodyBytes)})
			continue
		}
		key := method + " " + e.Request.URL + "\x00" + body
		start, terr := time.Parse(time.RFC3339Nano, e.StartedDateTime)
		dur := time.Duration(math.Max(e.Time, 0) * float64(time.Millisecond))
		// The replay client follows this entry's redirect (at most
		// maxFollowedRedirects hops): the entries the browser made to
		// follow it are the same requests, so they are folded into this step.
		var hops []int
		if follow != nil {
			for j := follow[ei]; j >= 0 && len(hops) < maxFollowedRedirects; j = follow[j] {
				hops = append(hops, j)
				dropped[j] = true
			}
		}
		if prev, ok := seen[key]; ok && (o.Weighted || !o.NoDedupe) {
			prev.count++
			continue
		}
		hs2 := &harStep{
			step: models.Step{
				Method:  method,
				URL:     e.Request.URL,
				Headers: headers,
				Body:    body,
			},
			key: key, start: start, end: start.Add(dur), count: 1, haveTimestamp: terr == nil,
			resp: &e.Response,
		}
		if len(hops) > 0 {
			chain := []string{method + " " + pathOf(e.Request.URL)}
			for _, j := range hops {
				f := &entries[j]
				hs2.via = append(hs2.via, hs2.resp)
				hs2.resp = &f.Response
				if fs, err := time.Parse(time.RFC3339Nano, f.StartedDateTime); err == nil && hs2.haveTimestamp {
					if fe := fs.Add(time.Duration(math.Max(f.Time, 0) * float64(time.Millisecond))); fe.After(hs2.end) {
						hs2.end = fe
					}
				}
				chain = append(chain, strings.ToUpper(f.Request.Method)+" "+redirectLabel(e.Request.URL, f.Request.URL))
			}
			hs2.redirect = redirectLabel(e.Request.URL, entries[hops[len(hops)-1]].Request.URL)
			folded = append(folded, strings.Join(chain, " -> "))
		}
		seen[key] = hs2
		steps = append(steps, hs2)
	}
	if len(folded) > 0 {
		notes = append(notes, fmt.Sprintf("folded %d recorded redirect(s) into the step that the redirect answered, which follows it on replay (--keep-redirects keeps them as separate steps): %s",
			len(folded), strings.Join(folded, "; ")))
	}
	if len(steps) == 0 {
		return cfg, skipped, nil, notes, fmt.Errorf("no requests left to benchmark after filtering (%d entries in the file); try --keep-static or another --include-host", len(hf.Log.Entries))
	}
	if !o.Weighted {
		// Sequence: order by start time (HAR files are usually ordered already).
		sort.SliceStable(steps, func(i, j int) bool {
			if steps[i].haveTimestamp && steps[j].haveTimestamp {
				return steps[i].start.Before(steps[j].start)
			}
			return false
		})
	}
	if len(steps) > o.MaxSteps {
		for _, s := range steps[o.MaxSteps:] {
			skipped = append(skipped, Skipped{shorten(s.step.Method + " " + s.step.URL), fmt.Sprintf("over the %d-step scenario limit (narrow it with --include-host)", o.MaxSteps)})
		}
		steps = steps[:o.MaxSteps]
	}
	out := make([]models.Step, len(steps))
	names := map[string]int{}
	for i, s := range steps {
		st := s.step
		name := st.Method + " " + pathOf(st.URL)
		if s.redirect != "" {
			name += " -> " + s.redirect
		}
		st.Name = uniqueName(names, name)
		if !o.NoChecks && s.resp != nil && s.resp.Status >= 200 && s.resp.Status < 600 {
			st.Check = []models.Check{{Status: models.Text(strconv.Itoa(s.resp.Status))}}
		}
		if o.Weighted {
			st.Weight = s.count
		} else if !o.NoThinkTime && i+1 < len(steps) && s.haveTimestamp && steps[i+1].haveTimestamp {
			gap := steps[i+1].start.Sub(s.end)
			if gap > 0 {
				ms := int(gap.Round(time.Millisecond) / time.Millisecond)
				st.ThinkTimeMs = min(ms, 60_000)
			}
		}
		out[i] = st
	}
	mode := models.ScenarioSequence
	if o.Weighted {
		mode = models.ScenarioWeighted
	}
	cfg.Scenario = &models.Scenario{Mode: mode, Steps: out}
	return cfg, skipped, steps, notes, nil
}

// unsent says why an entry is not a request the server answered, or "": no
// response was recorded (status 0: blocked by an extension, cancelled when
// the page moved on, or a network error), or the browser answered it from
// its cache or a service worker. Replaying those sends load the recorded
// session never sent, and their status checks could only fail.
func unsent(e harEntry, o HAROptions) string {
	if !o.KeepFailed && e.Response.Status == 0 {
		why := "no response was recorded (status 0: blocked, cancelled or failed in the browser"
		if e.Response.Error != "" {
			why += ": " + e.Response.Error
		}
		return why + "; --keep-failed keeps it)"
	}
	if !o.KeepCached {
		switch {
		case e.FromCache != "":
			return "answered from the browser's " + e.FromCache + " cache, so the server never saw it (--keep-cached keeps it)"
		case e.Response.ViaWorker:
			return "answered by the page's service worker; a request the worker sent on is its own entry (--keep-cached keeps it)"
		}
	}
	return ""
}

// browserOnlyAlways are headers no client sets by hand, kept out even with
// KeepBrowserHd: HTTP/2 pseudo-headers and the ones net/http writes itself.
func browserOnlyAlways(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, ":") || n == "host" || n == "content-length" || n == "connection" || n == "transfer-encoding"
}

func hasHeader(hs []harNV, name string) bool {
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			return true
		}
	}
	return false
}

func pathOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Path == "" {
		return "/"
	}
	return u.Path
}

func uniqueName(seen map[string]int, name string) string {
	seen[name]++
	if n := seen[name]; n > 1 {
		return fmt.Sprintf("%s #%d", name, n)
	}
	return name
}

func shorten(s string) string {
	if len(s) > 100 {
		return s[:97] + "..."
	}
	return s
}

// maxFollowedRedirects is how many redirects the replay client follows for
// one request (the engine's CheckRedirect stops at the third): a longer
// recorded chain keeps its later hops as steps of their own.
const maxFollowedRedirects = 2

// redirectFollowUps finds, for each recorded 3xx entry, the entry the
// browser made to follow it: the first of the next few entries whose method
// is the one a redirect of that status asks for (303, and 301/302 after
// anything but GET or HEAD, become GET without a body; 307/308 keep method
// and body; Go's client does the same) and whose URL is the Location
// resolved against the request URL. follow[i] is that entry, or -1. An
// entry is the follow-up of one redirect at most.
func redirectFollowUps(entries []harEntry) []int {
	const window = 10 // parallel requests can come between the two
	follow := make([]int, len(entries))
	claimed := make([]bool, len(entries))
	for i := range entries {
		follow[i] = -1
		e := &entries[i]
		method, target, keepBody, ok := redirectTarget(e)
		if !ok {
			continue
		}
		start, terr := time.Parse(time.RFC3339Nano, e.StartedDateTime)
		for j := i + 1; j < len(entries) && j <= i+window; j++ {
			f := &entries[j]
			if claimed[j] || !strings.EqualFold(f.Request.Method, method) {
				continue
			}
			fu, err := url.Parse(f.Request.URL)
			if err != nil {
				continue
			}
			fu.Fragment, fu.RawFragment = "", ""
			if fu.String() != target {
				continue
			}
			if keepBody && postText(e) != postText(f) {
				continue
			}
			if fs, err := time.Parse(time.RFC3339Nano, f.StartedDateTime); err == nil && terr == nil && fs.Before(start) {
				continue
			}
			follow[i], claimed[j] = j, true
			break
		}
	}
	return follow
}

// redirectTarget is what following entry e's redirect sends: method, URL
// (Location resolved against the request URL, no fragment) and whether the
// body goes along. ok is false when e is not a redirect with a Location.
func redirectTarget(e *harEntry) (method, target string, keepBody, ok bool) {
	method = strings.ToUpper(e.Request.Method)
	switch e.Response.Status {
	case 301, 302, 303:
		if method != "GET" && method != "HEAD" {
			method = "GET"
		}
	case 307, 308:
		keepBody = true
	default:
		return "", "", false, false
	}
	loc := ""
	for _, h := range e.Response.Headers {
		if strings.EqualFold(h.Name, "location") {
			loc = h.Value
			break
		}
	}
	if loc == "" {
		loc = e.Response.RedirectURL
	}
	base, err := url.Parse(e.Request.URL)
	if loc == "" || err != nil {
		return "", "", false, false
	}
	ref, err := url.Parse(strings.TrimSpace(loc))
	if err != nil {
		return "", "", false, false
	}
	u := base.ResolveReference(ref)
	u.Fragment, u.RawFragment = "", ""
	return method, u.String(), keepBody, true
}

func postText(e *harEntry) string {
	if e.Request.PostData == nil {
		return ""
	}
	return e.Request.PostData.Text
}

// redirectLabel names where a redirect went: the path on the same origin,
// the whole URL without its query on another.
func redirectLabel(from, to string) string {
	fu, err1 := url.Parse(from)
	tu, err2 := url.Parse(to)
	if err1 != nil || err2 != nil {
		return to
	}
	p := tu.Path
	if p == "" {
		p = "/"
	}
	if strings.EqualFold(fu.Scheme, tu.Scheme) && strings.EqualFold(fu.Host, tu.Host) {
		return p
	}
	return tu.Scheme + "://" + tu.Host + p
}

// decodableEncodings keeps the codings of an Accept-Encoding value that
// brench decodes for checks and extract (gzip, x-gzip, deflate, identity).
// ok is false when nothing was dropped.
func decodableEncodings(v string) (string, bool) {
	var keep []string
	dropped := false
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, _, _ := strings.Cut(part, ";")
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "gzip", "x-gzip", "deflate", "identity":
			keep = append(keep, part)
		default:
			dropped = true
		}
	}
	return strings.Join(keep, ", "), dropped
}
