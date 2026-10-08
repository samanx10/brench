package loadtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"text/template"

	"api-benchmark/internal/models"
)

// pickStep returns weighted random step; if all weights 0, uniform.
func pickStep(scenario *models.Scenario) models.Step {
	steps := scenario.Steps
	if len(steps) == 1 {
		return steps[0]
	}
	total := 0
	for _, s := range steps {
		w := s.Weight
		if w <= 0 {
			w = 1
		}
		total += w
	}
	r := rand.Intn(total)
	acc := 0
	for _, s := range steps {
		w := s.Weight
		if w <= 0 {
			w = 1
		}
		acc += w
		if r < acc {
			return s
		}
	}
	return steps[0]
}

// renderTemplate renders body with limited sandboxed funcs and data.
// data keys: RandInt, Prev (map[string]interface{}), CSV (if loaded)
// Only allow safe functions; no os access.
func renderTemplate(body string, data map[string]interface{}) (string, error) {
	if !strings.Contains(body, "{{") {
		return body, nil
	}
	funcMap := template.FuncMap{
		"randInt": func(min, max int) int {
			if max <= min {
				return min
			}
			return rand.Intn(max-min) + min
		},
		"upper": strings.ToUpper,
		"lower": strings.ToLower,
	}
	tmpl, err := template.New("body").Funcs(funcMap).Parse(body)
	if err != nil {
		return "", fmt.Errorf("template parse: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("template exec: %w", err)
	}
	return buf.String(), nil
}

// extractJSON extracts a simple dot path like "id" or "data.token" from JSON bytes.
// Returns stringified value or "" if not found.
func extractJSON(body []byte, path string) string {
	if path == "" {
		return ""
	}
	path = strings.TrimPrefix(path, ".")
	var raw interface{}
	if err := json.Unmarshal(body, &raw); err != nil {
		return ""
	}
	parts := strings.Split(path, ".")
	cur := raw
	for _, p := range parts {
		if m, ok := cur.(map[string]interface{}); ok {
			cur = m[p]
		} else {
			return ""
		}
		if cur == nil {
			return ""
		}
	}
	switch v := cur.(type) {
	case string:
		return v
	case float64:
		return fmt.Sprintf("%v", v)
	case bool:
		return fmt.Sprintf("%v", v)
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}
