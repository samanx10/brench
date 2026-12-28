package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// SchemaURL is where the committed config schema is served from, for the
// yaml-language-server line brench init and brench import write.
const SchemaURL = "https://raw.githubusercontent.com/samanx10/brench/main/schema/brench.schema.json"

// SchemaPath is the schema's path in the repository
// (go run ./scripts/schemagen writes it).
const SchemaPath = "schema/brench.schema.json"

// schemaModeline is the first line of a generated YAML config: editors with
// the YAML language server (VS Code's YAML extension, Neovim, Helix, Zed)
// then complete and check the file.
const schemaModeline = "# yaml-language-server: $schema=" + SchemaURL + "\n"

const textSchemaDesc = "text, a number, true/false or a list of numbers"

// ConfigSchema returns the JSON Schema (draft-07) of a brench config file,
// made from the config types themselves so it cannot drift from what brench
// run -f accepts.
func ConfigSchema() []byte {
	root := schemaObject(reflect.TypeOf(configDoc{}), "")
	root["$schema"] = "http://json-schema.org/draft-07/schema#"
	root["$id"] = SchemaURL
	root["title"] = "brench config"
	root["description"] = "A brench run config (brench run -f FILE). Every field: https://github.com/samanx10/brench/blob/main/docs/guide/config.md"
	// x-* keys at the top level hold YAML anchors (x-common: &common, then
	// <<: *common), as in docker compose; brench ignores them.
	root["patternProperties"] = map[string]any{"^x-": map[string]any{
		"description": "ignored by brench: a place for YAML anchors (x-common: &common, then <<: *common), as in docker compose"}}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(root) // maps of plain values: cannot fail
	return b.Bytes()
}

var (
	textType  = reflect.TypeOf(models.Text(""))
	modelsPkg = reflect.TypeOf(models.TestConfig{}).PkgPath()
	cliPkg    = reflect.TypeOf(configDoc{}).PkgPath()
)

// schemaObject describes struct type t; path is its place in the file
// (dotted JSON names, lists left out) for descriptions and enums.
func schemaObject(t reflect.Type, path string) map[string]any {
	props := map[string]any{}
	var addFields func(t reflect.Type)
	addFields = func(t reflect.Type) {
		for i := range t.NumField() {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if f.Anonymous && name == "" {
				addFields(f.Type)
				continue
			}
			if name == "" || name == "-" || !f.IsExported() || f.Tag.Get("yaml") == "-" {
				continue
			}
			p := name
			if path != "" {
				p = path + "." + name
			}
			props[name] = schemaFor(f.Type, p)
		}
	}
	addFields(t)
	return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
}

func schemaFor(t reflect.Type, path string) map[string]any {
	var s map[string]any
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	leaf := path[strings.LastIndexByte(path, '.')+1:]
	switch {
	case t == textType && (leaf == "duration" || leaf == "warmup" || leaf == "rampUp" || leaf == "timeout"):
		s = map[string]any{"type": []string{"string", "number"}, "pattern": `^\s*[0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h)?([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))*\s*$`}
	case t == textType:
		s = map[string]any{"type": []string{"string", "number", "boolean", "array"}, "items": map[string]any{"type": []string{"string", "number", "boolean"}}}
	case t.Kind() == reflect.String:
		s = map[string]any{"type": "string"}
	case t.Kind() == reflect.Bool:
		s = map[string]any{"type": "boolean"}
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Uint64:
		s = map[string]any{"type": "integer"}
	case t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64:
		s = map[string]any{"type": "number"}
	case t.Kind() == reflect.Slice:
		s = map[string]any{"type": "array", "items": schemaFor(t.Elem(), path)}
	case t.Kind() == reflect.Map && t.Key().Kind() == reflect.String:
		s = map[string]any{"type": "object", "additionalProperties": schemaFor(t.Elem(), path+".*")}
		switch {
		case leaf == "vars": // {{.Vars.NAME}} must be able to name it
			s["propertyNames"] = map[string]any{"pattern": "^[A-Za-z_][A-Za-z0-9_]*$"}
		case path == "benchmarks": // typed as brench run NAME
			s["propertyNames"] = map[string]any{"pattern": benchNameRE.String()}
		}
	case t.Kind() == reflect.Map:
		// requireStatus: {200: true}
		s = map[string]any{"type": "object", "patternProperties": map[string]any{"^[0-9]+$": schemaFor(t.Elem(), path+".*")}, "additionalProperties": false}
	case t.Kind() == reflect.Struct && (t.PkgPath() == modelsPkg || t.PkgPath() == cliPkg):
		s = schemaObject(t, path)
	default:
		s = map[string]any{}
	}
	// a benchmark (and its environments) takes the top level's keys
	key := strings.TrimPrefix(path, "benchmarks.*.")
	if key == "environments.*" || path == "benchmarks.*" {
		s["description"] = schemaDocs[key]
		return s
	}
	if d, ok := schemaDocs[key]; ok {
		s["description"] = d
	} else if d, ok := schemaDocs[strings.TrimPrefix(key, "environments.*.")]; ok {
		s["description"] = d // an environment's key reads as the top level's
	}
	if e, ok := schemaEnums[key]; ok {
		s["enum"] = e
	}
	if t == textType && s["description"] == nil {
		s["description"] = textSchemaDesc
	}
	if path == "$schema" {
		s["format"] = "uri"
	}
	return s
}

// schemaEnums are the fixed values of some fields (an environment takes
// the same ones: its path starts with "environments.*.").
var schemaEnums = func() map[string][]string {
	m := map[string][]string{
		"method":                     {"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "get", "post", "put", "patch", "delete", "head", "options"},
		"executor":                   {"", models.ExecutorClosed, models.ExecutorConstantRate},
		"protocol":                   {"", models.ProtocolHTTP, models.ProtocolWebSocket, models.ProtocolGRPC},
		"scenario.mode":              {models.ScenarioWeighted, models.ScenarioSequence},
		"websocket.mode":             {models.WSModeEcho, models.WSModeConnect, models.WSModeSubscribe},
		"http.version":               {"", "auto", "1.1", "2"},
		"tls.minVersion":             {"", "1.0", "1.1", "1.2", "1.3"},
		"data.mode":                  {models.DataSequential, models.DataRandom, models.DataUnique, models.DataPerWorker},
		"data.onEnd":                 {models.DataOnEndWrap, models.DataOnEndStop},
		"data.format":                {"csv", "tsv", "json", "text"},
		"scenario.steps.data.mode":   {models.DataSequential, models.DataRandom, models.DataUnique, models.DataPerWorker},
		"scenario.steps.data.onEnd":  {models.DataOnEndWrap, models.DataOnEndStop},
		"scenario.steps.data.format": {"csv", "tsv", "json", "text"},
	}
	for k, v := range m {
		m["environments.*."+k] = v
	}
	return m
}()

// schemaDocs are the hover texts of the fields, from docs/guide/config.md.
var schemaDocs = func() map[string]string {
	m := map[string]string{
		"$schema":                    "The JSON Schema an editor checks this file against. brench ignores it.",
		"environments":               "Named overlays picked with -e NAME (brench run -e staging). Each one overrides top-level keys; mappings such as headers and vars merge key by key.",
		"environments.*":             "An environment: any top-level key, overriding the file's value when picked with -e NAME.",
		"benchmarks":                 "Named runs of this project file: brench run NAME (or brench NAME), brench ls lists them. The top-level keys are their defaults.",
		"benchmarks.*":               "A benchmark: any top-level key (and environments of its own), laid over the file's top level.",
		"baseUrl":                    "Joined in front of every url without a scheme (url: /health). An absolute http(s) or ws(s) URL; may use ${env:NAME}, never {{ }}.",
		"vars":                       "Fixed values for {{.Vars.NAME}}, filled in when the file is loaded. May use ${env:NAME}.",
		"duration":                   "How long to measure, as a duration: 30s, 2m, 1m30s or seconds. The same as durationSeconds.",
		"warmup":                     "Load before the measured window, left out of every number: 5s. The same as warmupSeconds.",
		"rampUp":                     "Closed: start workers gradually; constant rate: ramp the rate from 0. A duration: 10s. The same as rampUpSeconds.",
		"timeout":                    "Whole-request timeout, a duration: 5s (1s to 60s). The same as timeoutSeconds.",
		"allowPrivate":               "Allow loopback and private targets for this config, like --allow-private. Only for servers you own.",
		"name":                       "Label for history and reports.",
		"url":                        "The target: https://host/path (or a path joined to baseUrl). Not needed when scenario is set. Templates allowed after the host.",
		"method":                     "HTTP method (default GET).",
		"headers":                    "Request headers, name to value. ${env:NAME} keeps secrets out of the file.",
		"body":                       "Request body (at most MAX_BODY_BYTES, 1 MiB by default). Templates allowed.",
		"durationSeconds":            "Measured window in seconds (default 10, at most MAX_DURATION_SECONDS).",
		"workers":                    "Closed loop: connections. Constant rate: the default maxInFlight (default 10).",
		"requestsPerSecond":          "Target rate. Above 0 selects the constant-rate executor unless executor says otherwise.",
		"rampUpSeconds":              "Closed: start workers gradually. Constant rate: ramp the rate up from 0.",
		"timeoutSeconds":             "Per-request timeout in seconds, 1 to 60 (default 10).",
		"executor":                   "closed or constant-rate. Default: constant-rate when requestsPerSecond is above 0, else closed.",
		"maxInFlight":                "Constant rate: most requests open at once; arrivals over it are counted as dropped.",
		"warmupSeconds":              "Seconds of load before the measured window, left out of every number.",
		"maxDialsPerSec":             "New connections per second (0 = the platform default, -1 = no limit).",
		"protocol":                   "http (default), websocket or grpc.",
		"websocket":                  "WebSocket options (protocol: websocket).",
		"grpc":                       "gRPC options (protocol: grpc).",
		"slo":                        "Service-level checks for the finished run, e.g. \"p99<200ms,error-rate<1%,rps>1000\". A miss exits 1.",
		"stages":                     "Load over time: a list of {durationSeconds, rate} (constant rate) or {durationSeconds, workers} (closed loop).",
		"tls":                        "Client TLS: insecure, sni, minVersion, caFile, caPem, certFile, keyFile.",
		"http":                       "HTTP protocol options.",
		"http.version":               "auto (default), 1.1 or 2.",
		"connection":                 "Connection options: proxy, resolve, connectTo, connectTimeoutMs, maxConns, disableKeepAlive.",
		"data":                       "Test data: rows from a CSV, TSV, JSON or text file (or inline) for {{.Data.COLUMN}}.",
		"data.file":                  "CSV (header row), TSV, JSON array of objects or text file (column line). Relative to this file.",
		"data.mode":                  "sequential (default), random, unique (each row once, then the run ends) or per-worker.",
		"check":                      "Response checks on every request, counted per check. A failed check is not a failed request.",
		"assertions":                 "Pass/fail gates for CI (exit 1 when missed).",
		"scenario":                   "Several steps instead of one url.",
		"scenario.mode":              "weighted (default: each iteration picks one step by weight) or sequence (every step in order).",
		"scenario.cookies":           "Give each virtual user a cookie jar.",
		"scenario.steps":             "The steps of the scenario.",
		"scenario.steps.url":         "The step's URL, or a path joined to baseUrl.",
		"scenario.steps.extract":     "Values for later steps as {{.Vars.NAME}}: a JSON path (data.token), header:NAME, cookie:NAME or regex:PATTERN.",
		"scenario.steps.weight":      "Weighted mode: relative weight (default 1).",
		"scenario.steps.thinkTimeMs": "Pause after this step, in milliseconds (sequence mode).",
		"check.status":               "Expected status: 200, 2xx, 200,201 or 200-299.",
		"check.json":                 "A JSON path in the body; with equals, its value.",
		"check.contains":             "Text the body must contain.",
		"check.maxMs":                "The request must finish within this many milliseconds.",
	}
	for k, v := range m {
		if !strings.HasPrefix(k, "environments") && k != "$schema" {
			m["environments.*."+k] = v
		}
	}
	return m
}()

const schemaHelp = `Usage:
  brench schema

Prints the JSON Schema (draft-07) of brench config files: every field, its
type, its allowed values and a one-line description. Editors use it for
autocomplete, hover help and red squiggles on typos.

brench init and brench import start the files they write with
  # yaml-language-server: $schema=` + SchemaURL + `
which VS Code's YAML extension (redhat.vscode-yaml), Neovim, Helix and Zed
read. For other files, add that line at the top, put "$schema": "..." in a
JSON config, or map the files in your editor settings (docs/guide/config.md
"Editor support").

Examples:
  brench schema > brench.schema.json     a local copy, for offline editors
  brench validate                        check a file from the command line
`

func (a *App) schema(args []string) int {
	if len(args) > 0 {
		if isHelpArg(args[0]) {
			a.showHelp(schemaHelp)
			return ExitOK
		}
		fmt.Fprintf(a.stderr, "brench schema takes no arguments, got %q\nRun 'brench help schema' for usage.\n", args[0])
		return ExitUsage
	}
	_, _ = a.stdout.Write(ConfigSchema())
	return ExitOK
}
