package importer

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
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
}

// HARResult is a HAR import: the config, what was left out and the values
// chained between steps.
type HARResult struct {
	Config       models.TestConfig
	Skipped      []Skipped
	Correlations []Correlation
	Notes        []string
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
	MimeType string  `json:"mimeType"`
	Text     string  `json:"text"`
	Params   []harNV `json:"params"`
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
	resp          *harResponse
}

// ImportHAR turns a browser HAR export into a scenario config: sequence mode
// (every request in order, with the pauses the browser made as think time)
// unless o.Weighted. Secrets are not touched here; call Secrets on the result.
func ImportHAR(data []byte, o HAROptions) (models.TestConfig, []Skipped, error) {
	r, err := ImportHARWith(data, o)
	return r.Config, r.Skipped, err
}

// ImportHARWith is ImportHAR with correlation: in sequence mode (unless
// o.NoCorrelate) values a response produced and a later request sent back
// become extract rules and {{.Vars.<name>}} references, and cookies the
// responses set are left to a cookie jar (scenario cookies: true).
func ImportHARWith(data []byte, o HAROptions) (HARResult, error) {
	var res HARResult
	cfg, skipped, steps, err := importHAR(data, o)
	res.Skipped = skipped
	if err != nil {
		return res, err
	}
	if !o.Weighted && !o.NoCorrelate {
		resps := make([]*harResponse, len(steps))
		jar := false
		for i, s := range steps {
			resps[i] = s.resp
			if s.resp != nil && len(s.resp.setCookies()) > 0 {
				jar = true
			}
		}
		res.Correlations = correlate(cfg.Scenario.Steps, resps, jar)
		cfg.Scenario.Cookies = jar
	} else if o.Weighted && !o.NoCorrelate {
		res.Notes = append(res.Notes, "weighted mode sends unrelated single requests, so no values are chained between them (use sequence mode for a session)")
	}
	res.Config = cfg
	return res, nil
}

func importHAR(data []byte, o HAROptions) (models.TestConfig, []Skipped, []*harStep, error) {
	var cfg models.TestConfig
	var hf harFile
	if err := json.Unmarshal(data, &hf); err != nil {
		return cfg, nil, nil, fmt.Errorf("not a HAR file (want the JSON your browser's Network tab saves with \"Save all as HAR\"): %v", err)
	}
	if o.MaxBodyBytes <= 0 {
		o.MaxBodyBytes = 1 << 20
	}
	if o.MaxSteps <= 0 {
		o.MaxSteps = MaxSteps
	}
	var skipped []Skipped
	var steps []*harStep
	seen := map[string]*harStep{}
	for _, e := range hf.Log.Entries {
		what := e.Request.Method + " " + e.Request.URL
		u, err := url.Parse(e.Request.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			skipped = append(skipped, Skipped{shorten(what), "not an http(s) URL"})
			continue
		}
		if !hostIncluded(u.Hostname(), o.IncludeHosts) {
			continue // filtered on purpose; not worth listing
		}
		method := strings.ToUpper(e.Request.Method)
		if method == "OPTIONS" && hasHeader(e.Request.Headers, "access-control-request-method") {
			skipped = append(skipped, Skipped{shorten(what), "CORS preflight (the browser sends it, a load generator does not need to)"})
			continue
		}
		if !o.KeepStatic && isStatic(e, u) {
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
			if body == "" && len(pd.Params) > 0 {
				parts := make([]string, len(pd.Params))
				for i, p := range pd.Params { // in the order the browser sent them
					parts[i] = url.QueryEscape(p.Name) + "=" + url.QueryEscape(p.Value)
				}
				body = strings.Join(parts, "&")
			}
			if pd.MimeType != "" && !hasHeader(e.Request.Headers, "content-type") {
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
		seen[key] = hs2
		steps = append(steps, hs2)
	}
	if len(steps) == 0 {
		return cfg, skipped, nil, fmt.Errorf("no requests left to benchmark after filtering (%d entries in the file); try --keep-static or another --include-host", len(hf.Log.Entries))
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
		st.Name = uniqueName(names, st.Method+" "+pathOf(st.URL))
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
	return cfg, skipped, steps, nil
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
