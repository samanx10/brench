// Command sessionapp is a small stateful web app for checking that a recorded
// browser session replays: brench import har must chain its tokens, ids and
// cookies for every step to succeed.
//
//	go run ./scripts/sessionapp                              # http://127.0.0.1:18520
//	go run ./scripts/sessionapp -record session.har          # drive an in-process app, write a HAR
//	go run ./scripts/sessionapp -record s.har -target http://127.0.0.1:18520
//
// The flow (every check fails with 401, 403 or 404):
//
//	GET    /login               HTML form with a hidden csrf_token; sets the pre-session cookie psid
//	POST   /login               form username, password, csrf_token (must match psid);
//	                            JSON {"access_token", "user": {"id"}}, sets the session cookie sid
//	POST   /api/items           Bearer token, sid cookie and X-CSRF-Token; 201 {"item": {"id"}} and an
//	                            absolute Location (http://host/api/items/ID)
//	GET    /api/items/{id}      Bearer token and sid; the item must belong to the user
//	GET    /api/items?owner=ID  Bearer token; owner must be the token's user
//	DELETE /api/items/{id}      Bearer token, sid and X-CSRF-Token; 204
//	GET    /welcome             sid cookie; 303 to /home and sets the cookie seen on the redirect
//	GET    /home                sid cookie and the seen cookie the redirect set
//
// The password is the one -password sets (default "demo-pass"). It only
// listens on loopback addresses: it is a test kit, not a service.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:18520", "listen address (loopback only)")
	record := flag.String("record", "", "drive the app like a browser and write the session as a HAR file here")
	target := flag.String("target", "", "with -record: the running app to drive (default: an in-process one)")
	password := flag.String("password", "demo-pass", "the password /login accepts")
	flag.Parse()

	if *record != "" {
		base := *target
		if base == "" {
			srv := httptest.NewServer(NewApp(*password))
			defer srv.Close()
			base = srv.URL
		}
		har, err := Record(base, *password)
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(*record, har, 0o600); err != nil {
			log.Fatal(err)
		}
		fmt.Fprintf(os.Stderr, "wrote %s\n", *record)
		return
	}
	host, _, err := net.SplitHostPort(*addr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		log.Fatalf("sessionapp listens on loopback addresses only, not %q", *addr)
	}
	srv := &http.Server{Addr: *addr, Handler: NewApp(*password), ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stderr, "sessionapp on http://%s\n", *addr)
	log.Fatal(srv.ListenAndServe())
}

type session struct {
	user, csrf, seen string
}

type item struct{ owner, name string }

// App is the stateful handler.
type App struct {
	password string
	mu       sync.Mutex
	pre      map[string]string // psid -> csrf token
	sessions map[string]session
	tokens   map[string]string // access token -> sid
	items    map[string]item
	// HomeHits counts GET /home: a replay that runs the recorded follow-up
	// of the /welcome redirect as a step of its own sends it twice.
	HomeHits atomic.Int64
	logins   map[string]int // successful sign-ins per user name (Logins)
}

// Logins returns how many times each user name signed in.
func (a *App) Logins() map[string]int {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[string]int, len(a.logins))
	for k, v := range a.logins {
		out[k] = v
	}
	return out
}

// NewApp returns the app's handler.
func NewApp(password string) *App {
	return &App{password: password, pre: map[string]string{}, sessions: map[string]session{},
		tokens: map[string]string{}, items: map[string]item{}, logins: map[string]int{}}
}

func randID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// auth checks the bearer token and, if needCookie, that the sid cookie is the
// token's session; with needCSRF also the X-CSRF-Token header.
func (a *App) auth(w http.ResponseWriter, r *http.Request, needCookie, needCSRF bool) (session, bool) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	a.mu.Lock()
	sid, found := a.tokens[tok]
	s := a.sessions[sid]
	a.mu.Unlock()
	if !ok || !found {
		http.Error(w, "bad or missing bearer token", http.StatusUnauthorized)
		return s, false
	}
	if needCookie {
		c, err := r.Cookie("sid")
		if err != nil || c.Value != sid {
			http.Error(w, "session cookie missing or not this token's", http.StatusUnauthorized)
			return s, false
		}
	}
	if needCSRF && r.Header.Get("X-CSRF-Token") != s.csrf {
		http.Error(w, "bad CSRF token", http.StatusForbidden)
		return s, false
	}
	return s, true
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/login" && r.Method == http.MethodGet:
		psid, csrf := randID("pre_"), randID("csrf_")
		a.mu.Lock()
		a.pre[psid] = csrf
		a.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "psid", Value: psid, Path: "/", HttpOnly: true})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><title>Sign in</title>
<form method="post" action="/login">
  <input type="hidden" name="csrf_token" value="%s">
  <input name="username"> <input type="password" name="password">
  <button>Sign in</button>
</form>
`, html.EscapeString(csrf))
	case r.URL.Path == "/login" && r.Method == http.MethodPost:
		c, err := r.Cookie("psid")
		if err != nil {
			http.Error(w, "no pre-session cookie", http.StatusForbidden)
			return
		}
		a.mu.Lock()
		csrf, ok := a.pre[c.Value]
		delete(a.pre, c.Value)
		a.mu.Unlock()
		if !ok || r.PostFormValue("csrf_token") != csrf {
			http.Error(w, "bad CSRF token", http.StatusForbidden)
			return
		}
		if r.PostFormValue("password") != a.password || r.PostFormValue("username") == "" {
			http.Error(w, "wrong user name or password", http.StatusUnauthorized)
			return
		}
		sid, tok, user := randID("sid_"), randID("at_"), randID("usr_")
		a.mu.Lock()
		a.sessions[sid] = session{user: user, csrf: csrf}
		a.tokens[tok] = sid
		a.logins[r.PostFormValue("username")]++
		a.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: sid, Path: "/", HttpOnly: true})
		writeJSON(w, http.StatusOK, map[string]any{"access_token": tok, "token_type": "Bearer",
			"user": map[string]any{"id": user, "name": r.PostFormValue("username")}})
	case r.URL.Path == "/api/items" && r.Method == http.MethodPost:
		s, ok := a.auth(w, r, true, true)
		if !ok {
			return
		}
		var in struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil || in.Name == "" {
			http.Error(w, "want {\"name\": ...}", http.StatusBadRequest)
			return
		}
		id := randID("itm_")
		a.mu.Lock()
		a.items[id] = item{owner: s.user, name: in.Name}
		a.mu.Unlock()
		w.Header().Set("Location", "http://"+r.Host+"/api/items/"+id)
		writeJSON(w, http.StatusCreated, map[string]any{"item": map[string]any{"id": id, "name": in.Name}})
	case r.URL.Path == "/api/items" && r.Method == http.MethodGet:
		s, ok := a.auth(w, r, false, false)
		if !ok {
			return
		}
		if r.URL.Query().Get("owner") != s.user {
			http.Error(w, "not your items", http.StatusForbidden)
			return
		}
		var list []map[string]string
		a.mu.Lock()
		for id, it := range a.items {
			if it.owner == s.user {
				list = append(list, map[string]string{"id": id, "name": it.name})
			}
		}
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"items": list})
	case strings.HasPrefix(r.URL.Path, "/api/items/"):
		id := strings.TrimPrefix(r.URL.Path, "/api/items/")
		del := r.Method == http.MethodDelete
		if r.Method != http.MethodGet && !del {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s, ok := a.auth(w, r, true, del)
		if !ok {
			return
		}
		a.mu.Lock()
		it, found := a.items[id]
		if found && it.owner == s.user && del {
			delete(a.items, id)
		}
		a.mu.Unlock()
		if !found || it.owner != s.user {
			http.NotFound(w, r)
			return
		}
		if del {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"item": map[string]any{"id": id, "name": it.name}})
	case r.URL.Path == "/welcome" && r.Method == http.MethodGet:
		sid, s, ok := a.cookieSession(w, r)
		if !ok {
			return
		}
		s.seen = randID("seen_")
		a.mu.Lock()
		a.sessions[sid] = s
		a.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "seen", Value: s.seen, Path: "/", HttpOnly: true})
		http.Redirect(w, r, "/home", http.StatusSeeOther)
	case r.URL.Path == "/home" && r.Method == http.MethodGet:
		a.HomeHits.Add(1)
		_, s, ok := a.cookieSession(w, r)
		if !ok {
			return
		}
		if c, err := r.Cookie("seen"); err != nil || s.seen == "" || c.Value != s.seen {
			http.Error(w, "the cookie /welcome set on its redirect is missing", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><title>Home</title><p>Welcome back.</p>\n")
	default:
		http.NotFound(w, r)
	}
}

// cookieSession is the session of the sid cookie (pages, not the API).
func (a *App) cookieSession(w http.ResponseWriter, r *http.Request) (string, session, bool) {
	c, err := r.Cookie("sid")
	if err != nil {
		http.Error(w, "no session cookie", http.StatusUnauthorized)
		return "", session{}, false
	}
	a.mu.Lock()
	s, ok := a.sessions[c.Value]
	a.mu.Unlock()
	if !ok {
		http.Error(w, "unknown session", http.StatusUnauthorized)
	}
	return c.Value, s, ok
}

// harNV, harEntry and friends are the HAR 1.2 subset Record writes.
type harNV struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type harEntry struct {
	StartedDateTime string  `json:"startedDateTime"`
	Time            float64 `json:"time"`
	ResourceType    string  `json:"_resourceType"`
	Request         struct {
		Method      string   `json:"method"`
		URL         string   `json:"url"`
		HTTPVersion string   `json:"httpVersion"`
		Headers     []harNV  `json:"headers"`
		PostData    *harPost `json:"postData,omitempty"`
	} `json:"request"`
	Response struct {
		Status      int     `json:"status"`
		StatusText  string  `json:"statusText"`
		HTTPVersion string  `json:"httpVersion"`
		Headers     []harNV `json:"headers"`
		Content     struct {
			Size     int    `json:"size"`
			MimeType string `json:"mimeType"`
			Text     string `json:"text,omitempty"`
		} `json:"content"`
		RedirectURL string `json:"redirectURL"`
	} `json:"response"`
}

type harPost struct {
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
}

// recorder is a RoundTripper that writes every exchange as a HAR entry, with
// timestamps 100 ms apart so a recording is the same shape every time.
type recorder struct {
	next    http.RoundTripper
	entries []harEntry
	start   time.Time
}

func headerList(h http.Header) []harNV {
	var out []harNV
	for _, k := range sortedKeys(h) {
		for _, v := range h[k] {
			out = append(out, harNV{Name: k, Value: v})
		}
	}
	return out
}

func sortedKeys(h http.Header) []string {
	keys := make([]string, 0, len(h))
	for k := range h {
		if k == "Date" { // changes every run
			continue
		}
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

func (rc *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	var e harEntry
	e.StartedDateTime = rc.start.Add(time.Duration(len(rc.entries)) * 100 * time.Millisecond).Format(time.RFC3339Nano)
	e.Time = 5
	e.ResourceType = "fetch"
	if req.Method == http.MethodGet && req.URL.Path == "/login" {
		e.ResourceType = "document"
	}

	e.Request.Method, e.Request.URL, e.Request.HTTPVersion = req.Method, req.URL.String(), "HTTP/1.1"
	e.Request.Headers = headerList(req.Header)
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		req.Body = io.NopCloser(bytes.NewReader(b))
		e.Request.PostData = &harPost{MimeType: req.Header.Get("Content-Type"), Text: string(b)}
	}
	resp, err := rc.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(b))
	e.Response.Status, e.Response.StatusText, e.Response.HTTPVersion = resp.StatusCode, http.StatusText(resp.StatusCode), "HTTP/1.1"
	e.Response.Headers = headerList(resp.Header)
	e.Response.Content.Size = len(b)
	e.Response.Content.MimeType = resp.Header.Get("Content-Type")
	e.Response.Content.Text = string(b)
	e.Response.RedirectURL = resp.Header.Get("Location")
	rc.entries = append(rc.entries, e)
	return resp, nil
}

// Record signs in to the app at base like a browser (cookie jar, form post,
// then the API calls the page's script makes) and returns the session as a
// HAR file. It fails if any step does not succeed.
func Record(base, password string) ([]byte, error) {
	jar, _ := cookiejar.New(nil)
	rc := &recorder{next: http.DefaultTransport, start: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)}
	c := &http.Client{Jar: jar, Transport: rc, Timeout: 10 * time.Second}
	browser := func(req *http.Request) {
		req.Header.Set("User-Agent", "Mozilla/5.0 (sessionapp recorder)")
		req.Header.Set("Accept-Language", "en")
	}
	do := func(method, path, ctype, body string, h map[string]string, want int) ([]byte, error) {
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, base+path, rd)
		if err != nil {
			return nil, err
		}
		browser(req)
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		for k, v := range h {
			req.Header.Set(k, v)
		}
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			return nil, fmt.Errorf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, want, b)
		}
		return b, nil
	}

	page, err := do("GET", "/login", "", "", nil, 200)
	if err != nil {
		return nil, err
	}
	const marker = `name="csrf_token" value="`
	i := bytes.Index(page, []byte(marker))
	if i < 0 {
		return nil, fmt.Errorf("no csrf_token in the login page")
	}
	rest := page[i+len(marker):]
	csrf := string(rest[:bytes.IndexByte(rest, '"')])
	form := url.Values{"username": {"demo"}, "password": {password}, "csrf_token": {csrf}}
	b, err := do("POST", "/login", "application/x-www-form-urlencoded", form.Encode(), nil, 200)
	if err != nil {
		return nil, err
	}
	var login struct {
		Token string `json:"access_token"`
		User  struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(b, &login); err != nil {
		return nil, err
	}
	api := map[string]string{"Authorization": "Bearer " + login.Token, "Accept": "application/json"}
	withCSRF := map[string]string{"Authorization": "Bearer " + login.Token, "Accept": "application/json", "X-CSRF-Token": csrf}
	b, err = do("POST", "/api/items", "application/json", `{"name":"demo item"}`, withCSRF, 201)
	if err != nil {
		return nil, err
	}
	var created struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	if err := json.Unmarshal(b, &created); err != nil {
		return nil, err
	}
	if _, err := do("GET", "/api/items/"+created.Item.ID, "", "", api, 200); err != nil {
		return nil, err
	}
	if _, err := do("GET", "/api/items?owner="+url.QueryEscape(login.User.ID), "", "", api, 200); err != nil {
		return nil, err
	}
	if _, err := do("DELETE", "/api/items/"+created.Item.ID, "", "", withCSRF, 204); err != nil {
		return nil, err
	}
	// The client follows the 303 (two HAR entries, as a browser records them).
	if _, err := do("GET", "/welcome", "", "", nil, 200); err != nil {
		return nil, err
	}
	har := map[string]any{"log": map[string]any{
		"version": "1.2",
		"creator": map[string]string{"name": "brench sessionapp", "version": "1"},
		"entries": rc.entries,
	}}
	return json.MarshalIndent(har, "", "  ")
}
