package importer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
	"gopkg.in/yaml.v3"
)

// MCP import: brench import mcp connects to a Model Context Protocol server
// over the Streamable HTTP transport, as a client would (initialize, the
// initialized notification, tools/list), and writes a weighted scenario: two
// once steps that open a session per virtual user, then one tools/call step
// per tool. Only the import talks MCP; the run is ordinary HTTP with the
// session id carried by extract and {{.Vars.session}}.

// MCPProtocolVersion is the protocol revision brench asks for.
const MCPProtocolVersion = "2025-06-18"

const (
	mcpMaxBody  = 4 << 20 // most bytes read from one response
	mcpMaxPages = 100     // most tools/list pages followed
	mcpMaxTools = 1000    // most tools read from tools/list
)

// MCPOptions controls an MCP import.
type MCPOptions struct {
	URL    string       // the server's Streamable HTTP endpoint, such as https://example.com/mcp
	Client *http.Client // sends the import's requests (the CLI passes one with the run's safety rules)
	// Headers are sent with every request of the import and copied into
	// the config (auth, tenant headers).
	Headers map[string]string
	// ProtocolVersion asked for in initialize (default MCPProtocolVersion).
	ProtocolVersion string
	// Args maps a tool name to its arguments (see ParseMCPArgs).
	Args map[string]MCPArgs
	// Tools picks tools by name, in this order (empty = every tool).
	Tools []string
	// Weights sets a tool's weight (default 1).
	Weights map[string]int
	// IncludeDestructive keeps tools annotated destructiveHint: true.
	IncludeDestructive bool
	MaxSteps           int    // 0 = MaxSteps; the two set-up steps count
	ClientVersion      string // clientInfo.version sent in initialize
}

// MCPArgs is one tool's arguments from an args file: an object (Object), or
// JSON text written as it is (Raw), templates allowed in both.
type MCPArgs struct {
	Object map[string]any
	Raw    string
}

// MCPServer is what the import learned about the server.
type MCPServer struct {
	Name, Version   string
	ProtocolVersion string // the version the server chose
	Stateful        bool   // it issued an Mcp-Session-Id
	SSE             bool   // it answered with text/event-stream
	Tools           int    // tools it listed
}

// MCPResult is an MCP import.
type MCPResult struct {
	Config  models.TestConfig
	Server  MCPServer
	Skipped []Skipped
	Notes   []string
}

// mcpTool is one entry of tools/list.
type mcpTool struct {
	Name        string `json:"name"`
	InputSchema struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	} `json:"inputSchema"`
	Annotations *struct {
		ReadOnlyHint    *bool `json:"readOnlyHint"`
		DestructiveHint *bool `json:"destructiveHint"`
	} `json:"annotations"`
}

// ParseMCPArgs reads an args file, JSON or YAML: a map from tool name to
// that tool's arguments. An object is sent as JSON; a string is taken as
// the arguments' JSON text, as written (for a number from a template:
// '{"a": {{randInt 1 100}}}'); null means {}.
func ParseMCPArgs(data []byte) (map[string]MCPArgs, error) {
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("not JSON or YAML: %v", firstLine(err.Error()))
	}
	out := make(map[string]MCPArgs, len(raw))
	for name, v := range raw {
		switch x := v.(type) {
		case nil:
			out[name] = MCPArgs{Object: map[string]any{}}
		case map[string]any:
			out[name] = MCPArgs{Object: x}
		case string:
			t := strings.TrimSpace(x)
			if !strings.HasPrefix(t, "{") {
				return nil, fmt.Errorf("tool %s: arguments written as text must be a JSON object, such as '{\"a\": {{randInt 1 10}}}'", name)
			}
			out[name] = MCPArgs{Raw: t}
		default:
			return nil, fmt.Errorf("tool %s: arguments must be an object of argument names and values, got %T", name, v)
		}
	}
	return out, nil
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

// ImportMCP connects to the server and builds the scenario.
func ImportMCP(ctx context.Context, o MCPOptions) (MCPResult, error) {
	var res MCPResult
	if o.Client == nil {
		o.Client = http.DefaultClient
	}
	if o.ProtocolVersion == "" {
		o.ProtocolVersion = MCPProtocolVersion
	}
	if o.MaxSteps <= 0 || o.MaxSteps > MaxSteps {
		o.MaxSteps = MaxSteps
	}
	if o.MaxSteps < 3 {
		return res, fmt.Errorf("--max-steps %d leaves no room for a tool: the set-up takes 2 steps", o.MaxSteps)
	}
	u, err := url.Parse(o.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return res, fmt.Errorf("%q is not an http(s) URL of an MCP endpoint (such as https://example.com/mcp)", o.URL)
	}
	c := &mcpClient{ctx: ctx, o: o}

	version := o.ClientVersion
	if version == "" {
		version = "dev"
	}
	initParams := map[string]any{
		"protocolVersion": o.ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "brench", "version": version},
	}
	init, hdr, err := c.call("initialize", initParams)
	if err != nil {
		return res, fmt.Errorf("initialize: %w", err)
	}
	var ir struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(init, &ir); err != nil {
		return res, fmt.Errorf("initialize: the result is not an InitializeResult: %v", err)
	}
	srv := MCPServer{Name: ir.ServerInfo.Name, Version: ir.ServerInfo.Version, ProtocolVersion: ir.ProtocolVersion, SSE: c.sse}
	if srv.ProtocolVersion == "" {
		srv.ProtocolVersion = o.ProtocolVersion
	} else if srv.ProtocolVersion != o.ProtocolVersion {
		res.Notes = append(res.Notes, fmt.Sprintf("asked for protocol %s, the server chose %s; the config sends MCP-Protocol-Version: %s", o.ProtocolVersion, srv.ProtocolVersion, srv.ProtocolVersion))
	}
	c.protocol = srv.ProtocolVersion
	if sid := hdr.Get("Mcp-Session-Id"); sid != "" {
		c.session, srv.Stateful = sid, true
		defer c.close()
	}
	if _, ok := ir.Capabilities["tools"]; !ok {
		return res, errors.New("the server does not offer tools (no tools capability in its initialize result), so there is nothing to call")
	}
	if err := c.notify("notifications/initialized"); err != nil {
		return res, fmt.Errorf("notifications/initialized: %w", err)
	}

	var tools []mcpTool
	cursor := ""
	for page := 0; ; page++ {
		if page == mcpMaxPages {
			res.Notes = append(res.Notes, fmt.Sprintf("read the first %d pages of tools/list only", mcpMaxPages))
			break
		}
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, _, err := c.call("tools/list", params)
		if err != nil {
			return res, fmt.Errorf("tools/list: %w", err)
		}
		var lr struct {
			Tools      []mcpTool `json:"tools"`
			NextCursor string    `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &lr); err != nil {
			return res, fmt.Errorf("tools/list: the result is not a tool list: %v", err)
		}
		tools = append(tools, lr.Tools...)
		if len(tools) >= mcpMaxTools {
			tools = tools[:mcpMaxTools]
			res.Notes = append(res.Notes, fmt.Sprintf("read the first %d tools only", mcpMaxTools))
			break
		}
		if lr.NextCursor == "" || lr.NextCursor == cursor {
			break
		}
		cursor = lr.NextCursor
	}
	srv.Tools = len(tools)
	srv.SSE = srv.SSE || c.sse
	res.Server = srv
	if len(tools) == 0 {
		return res, errors.New("the server lists no tools")
	}

	picked, skipped, notes, err := pickTools(tools, o)
	res.Skipped, res.Notes = append(res.Skipped, skipped...), append(res.Notes, notes...)
	if err != nil {
		return res, err
	}
	if room := o.MaxSteps - 2; len(picked) > room {
		for _, t := range picked[room:] {
			res.Skipped = append(res.Skipped, Skipped{"tool " + t.Name, fmt.Sprintf("over the %d-step scenario limit (the set-up takes 2; pick tools with --tools)", o.MaxSteps)})
		}
		picked = picked[:room]
	}
	if len(picked) == 0 {
		return res, errors.New("no tool left to call (see the skipped tools above)")
	}
	cfg, err := mcpConfig(o, srv, picked, c.spaced)
	if err != nil {
		return res, err
	}
	res.Config = cfg
	return res, nil
}

// pickTools applies --tools, the destructive rule and the args file.
func pickTools(tools []mcpTool, o MCPOptions) (picked []mcpTool, skipped []Skipped, notes []string, err error) {
	byName := make(map[string]mcpTool, len(tools))
	var names []string
	for _, t := range tools {
		if _, dup := byName[t.Name]; dup || t.Name == "" {
			continue
		}
		byName[t.Name] = t
		names = append(names, t.Name)
	}
	list := tools
	if len(o.Tools) > 0 {
		list = nil
		seen := map[string]bool{}
		for _, n := range o.Tools {
			t, ok := byName[n]
			if !ok {
				return nil, nil, nil, fmt.Errorf("--tools: the server has no tool %q (it has: %s)", n, listNames(names))
			}
			if !seen[n] {
				seen[n] = true
				list = append(list, t)
			}
		}
	}
	for n := range o.Weights {
		if _, ok := byName[n]; !ok {
			return nil, nil, nil, fmt.Errorf("--weight: the server has no tool %q (it has: %s)", n, listNames(names))
		}
	}
	var argNames []string
	for n := range o.Args {
		argNames = append(argNames, n)
	}
	sort.Strings(argNames)
	for _, n := range argNames {
		if _, ok := byName[n]; !ok {
			notes = append(notes, fmt.Sprintf("the args file has arguments for %q, which the server does not list", n))
		}
	}
	var mutating []string
	seen := map[string]bool{}
	for _, t := range list {
		if seen[t.Name] || t.Name == "" {
			continue
		}
		seen[t.Name] = true
		if a := t.Annotations; a != nil && a.DestructiveHint != nil && *a.DestructiveHint && !o.IncludeDestructive {
			skipped = append(skipped, Skipped{"tool " + t.Name, "marked destructive (destructiveHint: true); pass --include-destructive to call it under load"})
			continue
		}
		if _, ok := o.Args[t.Name]; !ok && len(t.InputSchema.Required) > 0 {
			skipped = append(skipped, Skipped{"tool " + t.Name, fmt.Sprintf("needs arguments %s: add them to the --args file", strings.Join(t.InputSchema.Required, ", "))})
			continue
		}
		if a, ok := o.Args[t.Name]; ok && a.Object != nil {
			var missing []string
			for _, r := range t.InputSchema.Required {
				if _, ok := a.Object[r]; !ok {
					missing = append(missing, r)
				}
			}
			if len(missing) > 0 {
				notes = append(notes, fmt.Sprintf("the args for %s leave out required %s; the server will probably refuse those calls", t.Name, strings.Join(missing, ", ")))
			}
		}
		if t.Annotations == nil || t.Annotations.ReadOnlyHint == nil || !*t.Annotations.ReadOnlyHint {
			mutating = append(mutating, t.Name)
		}
		picked = append(picked, t)
	}
	if len(mutating) > 0 && len(picked) > 0 {
		notes = append(notes, fmt.Sprintf("not marked read-only, called on every pick: %s; benchmark a server whose data you may change", strings.Join(mutating, ", ")))
	}
	return picked, skipped, notes, nil
}

func listNames(names []string) string {
	if len(names) > 12 {
		return strings.Join(names[:12], ", ") + fmt.Sprintf(" and %d more", len(names)-12)
	}
	return strings.Join(names, ", ")
}

// mcpConfig writes the scenario.
func mcpConfig(o MCPOptions, srv MCPServer, tools []mcpTool, spaced bool) (models.TestConfig, error) {
	headers := map[string]string{
		"Accept":       "application/json, text/event-stream",
		"Content-Type": "application/json",
	}
	for k, v := range o.Headers {
		headers[k] = v
	}
	version := o.ClientVersion
	if version == "" {
		version = "dev"
	}
	pv, _ := marshalNoEscape(o.ProtocolVersion)
	cv, _ := marshalNoEscape(version)
	initBody := `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":` + pv +
		`,"capabilities":{},"clientInfo":{"name":"brench","version":` + cv + `}}}`
	session := func() map[string]string {
		h := map[string]string{"MCP-Protocol-Version": srv.ProtocolVersion}
		if srv.Stateful {
			h["Mcp-Session-Id"] = "{{.Vars.session}}"
		}
		return h
	}
	initStep := models.Step{
		Name: "initialize", Method: http.MethodPost, URL: o.URL, Body: initBody, Once: true,
		Check: []models.Check{{Status: "2xx"}, resultCheck()},
	}
	if srv.Stateful {
		initStep.Extract = map[string]string{"session": "header:Mcp-Session-Id"}
	}
	steps := []models.Step{initStep, {
		Name: "notifications/initialized", Method: http.MethodPost, URL: o.URL, Headers: session(),
		Body: `{"jsonrpc":"2.0","method":"notifications/initialized"}`, Once: true,
		Check: []models.Check{{Status: "2xx"}},
	}}
	isError := `"isError":true`
	if spaced {
		isError = `"isError": true`
	}
	for _, t := range tools {
		args, err := toolArgs(t, o.Args)
		if err != nil {
			return models.TestConfig{}, err
		}
		name, _ := marshalNoEscape(t.Name)
		w := o.Weights[t.Name]
		if w <= 0 {
			w = 1
		}
		steps = append(steps, models.Step{
			Name: "tools/call " + t.Name, Method: http.MethodPost, URL: o.URL, Headers: session(),
			Body:   `{"jsonrpc":"2.0","id":{{.RandInt}},"method":"tools/call","params":{"name":` + name + `,"arguments":` + args + `}}`,
			Weight: w,
			Check: []models.Check{
				{Status: "2xx"},
				resultCheck(),
				{Name: "no isError: true", NotContains: isError},
			},
		})
	}
	name := srv.Name
	if name == "" {
		u, _ := url.Parse(o.URL)
		name = u.Hostname()
	}
	return models.TestConfig{
		Name:     name,
		Method:   http.MethodPost,
		Headers:  headers,
		Scenario: &models.Scenario{Mode: models.ScenarioWeighted, Steps: steps},
	}, nil
}

// resultCheck passes when the body holds a JSON-RPC result member: a
// response has either result or error, so it fails on a JSON-RPC error. It
// reads an SSE body as well as a JSON one. It is a pattern rather than a
// json check (json checks read SSE answers too) because a pattern needs no
// JSON parse per call and still matches a large tool result that the
// response body limit cut short, where the JSON would not parse.
// Quotes inside a JSON string are escaped (\"result\"), so text that only
// mentions "result" does not match.
func resultCheck() models.Check {
	return models.Check{Name: "JSON-RPC result, not error", Matches: `"result"\s*:`}
}

// toolArgs is the arguments JSON for a tool's step.
func toolArgs(t mcpTool, all map[string]MCPArgs) (string, error) {
	a, ok := all[t.Name]
	if !ok {
		return "{}", nil
	}
	if a.Raw != "" {
		return a.Raw, nil
	}
	keys := make([]string, 0, len(a.Object))
	for k := range a.Object {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kj, err := marshalNoEscape(k)
		if err != nil {
			return "", err
		}
		b.WriteString(kj + ":")
		v := a.Object[k]
		if s, ok := v.(string); ok && wholeTemplate(s) && scalarType(t.InputSchema.Properties[k]) {
			// {{randInt 1 100}} for an integer argument: sent as a number.
			b.WriteString(s)
			continue
		}
		vj, err := marshalNoEscape(v)
		if err != nil {
			return "", fmt.Errorf("args for %s: %s: %v", t.Name, k, err)
		}
		b.WriteString(vj)
	}
	b.WriteByte('}')
	return b.String(), nil
}

var templateRe = regexp.MustCompile(`\{\{.*?\}\}`)

// wholeTemplate is a value that is one template action and nothing else.
func wholeTemplate(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "{{") && strings.HasSuffix(s, "}}") && strings.Count(s, "{{") == 1
}

// scalarType reports whether a property schema is a number, an integer or
// a boolean, whose template value is written without quotes.
func scalarType(schema json.RawMessage) bool {
	var s struct {
		Type any `json:"type"`
	}
	if json.Unmarshal(schema, &s) != nil {
		return false
	}
	is := func(t string) bool { return t == "integer" || t == "number" || t == "boolean" }
	switch t := s.Type.(type) {
	case string:
		return is(t)
	case []any:
		for _, x := range t {
			if xs, ok := x.(string); ok && is(xs) {
				return true
			}
		}
	}
	return false
}

// marshalNoEscape writes v as JSON without HTML escaping, and with the
// quotes and backslashes inside template actions unescaped, so that
// "{{randItem \"a\" \"b\"}}" reads as the template {{randItem "a" "b"}}.
func marshalNoEscape(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	s := strings.TrimSuffix(buf.String(), "\n")
	return templateRe.ReplaceAllStringFunc(s, func(m string) string {
		return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(m)
	}), nil
}

// mcpClient is the import's MCP client.
type mcpClient struct {
	ctx      context.Context
	o        MCPOptions
	protocol string // set after initialize
	session  string
	nextID   int
	sse      bool // a response came as text/event-stream
	spaced   bool // the server writes "key": value with a space
	styled   bool // spaced has been decided
}

func (c *mcpClient) request(method string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(c.ctx, method, c.o.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range c.o.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.protocol != "" {
		req.Header.Set("MCP-Protocol-Version", c.protocol)
	}
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	return c.o.Client.Do(req)
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

// call sends a request and returns its result.
func (c *mcpClient) call(method string, params any) (json.RawMessage, http.Header, error) {
	c.nextID++
	id := c.nextID
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, nil, err
	}
	resp, err := c.request(http.MethodPost, body)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if err := httpError(resp); err != nil {
		return nil, resp.Header, err
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	var msg *rpcMessage
	switch ct {
	case "application/json":
		msg, err = c.readJSON(resp.Body, id)
	case "text/event-stream":
		c.sse = true
		msg, err = c.readSSE(resp.Body, id)
	default:
		return nil, resp.Header, fmt.Errorf("the response is %q, not application/json or text/event-stream: is %s a Streamable HTTP MCP endpoint?", orNone(resp.Header.Get("Content-Type")), c.o.URL)
	}
	if err != nil {
		return nil, resp.Header, err
	}
	if msg.Error != nil {
		return nil, resp.Header, fmt.Errorf("the server answered with JSON-RPC error %d: %s", msg.Error.Code, msg.Error.Message)
	}
	if len(msg.Result) == 0 {
		return nil, resp.Header, errors.New("the response has neither a result nor an error")
	}
	return msg.Result, resp.Header, nil
}

func orNone(s string) string {
	if s == "" {
		return "no Content-Type"
	}
	return s
}

// notify sends a notification; the server answers 202 Accepted.
func (c *mcpClient) notify(method string) error {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	resp, err := c.request(http.MethodPost, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, mcpMaxBody))
	return httpError(resp)
}

// close ends the session (DELETE); a server may refuse with 405, which is fine.
func (c *mcpClient) close() {
	resp, err := c.request(http.MethodDelete, nil)
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
	}
}

// httpError explains a non-2xx answer.
func httpError(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	text := strings.Join(strings.Fields(string(b)), " ")
	if len(text) > 200 {
		text = text[:200] + "..."
	}
	msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
	if text != "" {
		msg += ": " + text
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		msg += " (pass the server's credentials with --bearer TOKEN or -H 'Authorization: ...')"
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		msg += " (is this the MCP endpoint? Streamable HTTP servers usually serve it at /mcp)"
	case http.StatusNotAcceptable, http.StatusUnsupportedMediaType:
		msg += " (the server does not take Streamable HTTP requests here)"
	}
	return errors.New(msg)
}

// style notes once whether the server puts a space after a key's colon,
// so the isError check matches how the server writes it.
func (c *mcpClient) style(raw []byte) {
	if c.styled {
		return
	}
	switch {
	case bytes.Contains(raw, []byte(`"jsonrpc": "`)):
		c.spaced, c.styled = true, true
	case bytes.Contains(raw, []byte(`"jsonrpc":"`)):
		c.styled = true
	}
}

// readJSON reads a JSON body: one message, or a batch holding the answer.
func (c *mcpClient) readJSON(r io.Reader, id int) (*rpcMessage, error) {
	data, err := io.ReadAll(io.LimitReader(r, mcpMaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > mcpMaxBody {
		return nil, fmt.Errorf("the response is larger than %d MiB", mcpMaxBody>>20)
	}
	c.style(data)
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		var batch []rpcMessage
		if err := json.Unmarshal(data, &batch); err != nil {
			return nil, fmt.Errorf("the response is not JSON-RPC: %v", err)
		}
		for i := range batch {
			if sameID(batch[i].ID, id) {
				return &batch[i], nil
			}
		}
		return nil, errors.New("the response holds no answer to the request")
	}
	var m rpcMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("the response is not JSON-RPC: %v", err)
	}
	if !sameID(m.ID, id) {
		return nil, fmt.Errorf("the response answers id %s, not %d", string(m.ID), id)
	}
	return &m, nil
}

// readSSE reads events until the answer to id arrives. Other messages (log
// and progress notifications, server requests) are skipped.
func (c *mcpClient) readSSE(r io.Reader, id int) (*rpcMessage, error) {
	sc := bufio.NewScanner(io.LimitReader(r, mcpMaxBody))
	sc.Buffer(make([]byte, 64<<10), mcpMaxBody)
	var data []string
	event := ""
	dispatch := func() (*rpcMessage, error) {
		defer func() { data, event = nil, "" }()
		if len(data) == 0 || (event != "" && event != "message") {
			return nil, nil
		}
		payload := []byte(strings.Join(data, "\n"))
		var m rpcMessage
		if err := json.Unmarshal(payload, &m); err != nil {
			return nil, fmt.Errorf("an SSE event is not JSON-RPC: %v", err)
		}
		if m.Method == "" && sameID(m.ID, id) {
			c.style(payload)
			return &m, nil
		}
		return nil, nil
	}
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		switch {
		case line == "":
			if m, err := dispatch(); m != nil || err != nil {
				return m, err
			}
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading the event stream: %v", err)
	}
	if m, err := dispatch(); m != nil || err != nil {
		return m, err
	}
	return nil, errors.New("the event stream ended without an answer to the request")
}

// sameID compares a JSON-RPC id with the number brench sent.
func sameID(raw json.RawMessage, id int) bool {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	n, err := strconv.Atoi(s)
	return err == nil && n == id
}
