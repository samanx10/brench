package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
)

// Start bodies (POST /api/tests, /api/find, /api/compare, /api/llm) are
// checked for top-level keys the server does not know. encoding/json drops
// them silently, so a typo or a config-file-only key ("rate", "duration":
// "30s") started a different run than the one asked for, at full speed or
// for the default 10 s. Config files refuse unknown keys; the API now does
// too. "$schema" and "x-*" keys are ignored, as in config files.

// fileOnlyKeys are config-file keys brench run resolves when it loads a
// file; the API takes the resolved config.
var fileOnlyKeys = map[string]string{
	"duration":     `"duration" is a config-file key: the API takes whole seconds as "durationSeconds"`,
	"warmup":       `"warmup" is a config-file key: the API takes whole seconds as "warmupSeconds"`,
	"rampup":       `"rampUp" is a config-file key: the API takes whole seconds as "rampUpSeconds"`,
	"timeout":      `"timeout" is a config-file key: the API takes whole seconds as "timeoutSeconds"`,
	"baseurl":      `"baseUrl" is a config-file key that brench run joins into each url when it loads the file: send full URLs`,
	"vars":         `"vars" is a config-file key that brench run fills in when it loads the file: send the values in place`,
	"environments": `"environments" is a config-file key that brench run -e NAME resolves: send the resolved config`,
	"benchmarks":   `"benchmarks" is a config-file key that brench run NAME resolves: send one benchmark's resolved config`,
	"allowprivate": `"allowPrivate" cannot be set per request: the server decides (brench serve --allow-private or --allow-loopback)`,
}

// jsonKeys returns the lower-cased JSON names of t's fields, embedded
// structs included (encoding/json matches names without regard to case).
func jsonKeys(t reflect.Type, into map[string]bool) map[string]bool {
	if into == nil {
		into = map[string]bool{}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				jsonKeys(ft, into)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		into[strings.ToLower(name)] = true
	}
	return into
}

// unknownKey returns the first top-level key of raw (a JSON object) that v's
// type does not have, or "". A body that is not an object is left to the
// decoder's own error.
func unknownKey(raw []byte, v any) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	known := jsonKeys(reflect.TypeOf(v), nil)
	var bad []string
	for k := range m {
		if k == "$schema" || strings.HasPrefix(k, "x-") || known[strings.ToLower(k)] {
			continue
		}
		bad = append(bad, k)
	}
	if len(bad) == 0 {
		return ""
	}
	sort.Strings(bad)
	return bad[0]
}

func unknownKeyError(key string) error {
	if msg, ok := fileOnlyKeys[strings.ToLower(key)]; ok {
		return fmt.Errorf("%s", msg)
	}
	return fmt.Errorf("unknown field %q: brench would ignore it, so this would not run what you asked for (check the name against the docs)", key)
}

// decodeStart decodes a start body (at most 1 MiB) into v, refusing
// top-level keys v does not have. nested names objects whose keys are
// checked too, with the type they decode into (a comparison's "base"); a
// top-level key that belongs in one of them is named as such.
func decodeStart(w http.ResponseWriter, r *http.Request, v any, nested map[string]any) error {
	var raw json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&raw); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if k := unknownKey(raw, v); k != "" {
		for name, t := range nested {
			if jsonKeys(reflect.TypeOf(t), nil)[strings.ToLower(k)] {
				return fmt.Errorf("%q goes inside %q, with the other settings both sides share; at the top level brench would ignore it", k, name)
			}
		}
		return unknownKeyError(k)
	}
	if len(nested) > 0 {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) == nil {
			for k, nv := range m {
				for name, t := range nested {
					if strings.EqualFold(k, name) {
						if bad := unknownKey(nv, t); bad != "" {
							return fmt.Errorf("%s: %w", k, unknownKeyError(bad))
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}
