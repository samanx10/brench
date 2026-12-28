package models

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Test data (TestConfig.Data, Step.Data): rows read from a CSV, JSON or
// text file, or given inline, that templates read as {{.Data.<column>}}.
// docs/guide/config.md "Test data" and docs/report-schema.md describe them.

// Data modes: how an iteration picks its row.
const (
	// DataSequential: rows in file order from one cursor shared by every
	// worker; at the end it wraps to the first row (onEnd: wrap, the
	// default) or ends the run (onEnd: stop).
	DataSequential = "sequential"
	// DataRandom: a random row per iteration, from the worker's own random
	// source (repeatable with --seed).
	DataRandom = "random"
	// DataUnique: every row at most once in the whole run (all workers, and
	// all agents of a distributed run); the run ends when they are used up.
	DataUnique = "unique"
	// DataPerWorker: worker i always uses row i (wrapping when there are
	// more workers than rows): one virtual user, one identity.
	DataPerWorker = "per-worker"
)

// What a sequential source does when its rows are used up.
const (
	DataOnEndWrap = "wrap"
	DataOnEndStop = "stop"
)

// DataSource is one set of test data rows. Exactly one of File and Rows is
// set in a config that runs; a stored or shared config keeps only the file
// name and RowCount/Columns (values are never stored, see Public).
type DataSource struct {
	// File is a CSV (header row = column names), TSV, JSON (an array of
	// objects) or text file (one row per line, column "line"). Relative paths
	// are relative to the config file. Local runs only: the serve API, MCP
	// and agents refuse it (a distributed controller reads the file and sends
	// the rows).
	File string `json:"file,omitempty" yaml:"file,omitempty"`
	// Format overrides the type the file extension gives: csv, tsv, json or
	// text.
	Format string `json:"format,omitempty" yaml:"format,omitempty"`
	// Rows are inline rows, column name to value. The API and MCP take at
	// most MaxInlineDataRows rows (loadtest.CheckRemoteConfig).
	Rows []map[string]string `json:"rows,omitempty" yaml:"rows,omitempty"`
	// Mode is DataSequential (default), DataRandom, DataUnique or
	// DataPerWorker.
	Mode string `json:"mode,omitempty" yaml:"mode,omitempty"`
	// OnEnd is what a sequential source does at its last row: DataOnEndWrap
	// (default) or DataOnEndStop. Unique always stops.
	OnEnd string `json:"onEnd,omitempty" yaml:"onEnd,omitempty"`
	// Public names columns of inline rows whose values may stay in stored
	// and shared configs (a region or a plan name); every other value is
	// removed. A file's values are never stored, public or not.
	Public []string `json:"public,omitempty" yaml:"public,omitempty"`
	// Name labels the source in reports (default: the file name, or
	// "inline").
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// RowCount and Columns describe the rows a stored or shared config no
	// longer holds. They are written by redaction and ignored by a run.
	RowCount int      `json:"rowCount,omitempty" yaml:"rowCount,omitempty"`
	Columns  []string `json:"columns,omitempty" yaml:"columns,omitempty"`
	// WorkerOffset is set by a distributed controller for per-worker data:
	// the run-wide index of this agent's first worker, so worker i of the
	// whole run uses row i. Not a config-file field.
	WorkerOffset int `json:"workerOffset,omitempty" yaml:"-"`
}

// Label is the name reports show for d.
func (d *DataSource) Label() string {
	switch {
	case d == nil:
		return ""
	case d.Name != "":
		return d.Name
	case d.File != "":
		return d.File[strings.LastIndexAny(d.File, `/\`)+1:]
	}
	return "inline"
}

// Check is one response check of a step (Step.Check) or of every request
// (TestConfig.Check). It names one subject and what it must be:
//
//	status: 200 | "2xx" | "200,201" | "200-299"
//	header: NAME  [contains | notContains | matches | notMatches | equals | exists: false]
//	json: PATH    [equals | exists | lt | lte | gt | gte | contains | notContains | matches | notMatches]
//	contains, notContains, matches, notMatches (no header or json: the body)
//	maxMs: 500    (this request's latency, from its intended start)
//
// A failed check does not fail the request: it is counted per check
// (FinalResult.Checks) and gated with --slo checks>99% or the step's own
// numbers. A request that got no response fails every check.
type Check struct {
	// Name labels the check in reports (default: written from the check,
	// such as "status is 200").
	Name        string `json:"name,omitempty" yaml:"name,omitempty"`
	Status      Text   `json:"status,omitempty" yaml:"status,omitempty"`
	Header      string `json:"header,omitempty" yaml:"header,omitempty"`
	JSON        string `json:"json,omitempty" yaml:"json,omitempty"`
	Contains    string `json:"contains,omitempty" yaml:"contains,omitempty"`
	NotContains string `json:"notContains,omitempty" yaml:"notContains,omitempty"`
	Matches     string `json:"matches,omitempty" yaml:"matches,omitempty"`
	// NotMatches passes when the Go regular expression does not match.
	NotMatches string `json:"notMatches,omitempty" yaml:"notMatches,omitempty"`
	// Equals is the exact value a header or JSON value must have. nil is
	// no equals condition; a set empty value (equals: "", --check
	// json=PATH=) wants the empty string.
	Equals *Text    `json:"equals,omitempty" yaml:"equals,omitempty"`
	Exists *bool    `json:"exists,omitempty" yaml:"exists,omitempty"`
	LT     *float64 `json:"lt,omitempty" yaml:"lt,omitempty"`
	LTE    *float64 `json:"lte,omitempty" yaml:"lte,omitempty"`
	GT     *float64 `json:"gt,omitempty" yaml:"gt,omitempty"`
	GTE    *float64 `json:"gte,omitempty" yaml:"gte,omitempty"`
	MaxMs  float64  `json:"maxMs,omitempty" yaml:"maxMs,omitempty"`
}

// Text is a string that a JSON config may also write as a number, a
// boolean or a list of numbers (status: [200, 201] is "200,201"). YAML
// scalars decode into it as written.
type Text string

// UnmarshalYAML takes a scalar as written, or a list of scalars (joined
// with commas, as UnmarshalJSON does): status: [200, 201].
func (t *Text) UnmarshalYAML(unmarshal func(any) error) error {
	var s string
	if err := unmarshal(&s); err == nil {
		*t = Text(s)
		return nil
	}
	var list []string
	if err := unmarshal(&list); err != nil {
		return fmt.Errorf("want a value or a list of values")
	}
	*t = Text(strings.Join(list, ","))
	return nil
}

// UnmarshalJSON takes a string, number, boolean or array of scalars.
func (t *Text) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0 || string(b) == "null":
		*t = ""
		return nil
	case b[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*t = Text(s)
		return nil
	case b[0] == '[':
		var items []json.RawMessage
		if err := json.Unmarshal(b, &items); err != nil {
			return err
		}
		parts := make([]string, 0, len(items))
		for _, it := range items {
			var x Text
			if err := x.UnmarshalJSON(it); err != nil {
				return err
			}
			parts = append(parts, string(x))
		}
		*t = Text(strings.Join(parts, ","))
		return nil
	case b[0] == '{':
		return fmt.Errorf("want a string or a number, got an object")
	}
	if string(b) == "true" || string(b) == "false" {
		*t = Text(b)
		return nil
	}
	if _, err := strconv.ParseFloat(string(b), 64); err != nil {
		return fmt.Errorf("want a string or a number, got %s", b)
	}
	*t = Text(b)
	return nil
}

// CheckStat counts one check over the measured window.
type CheckStat struct {
	Step   string `json:"step,omitempty"` // the step's name; absent for a single-URL run
	Name   string `json:"name"`
	Passes int64  `json:"passes"`
	Fails  int64  `json:"fails"`
	// Cut counts the fails on a response whose body was longer than
	// Limits.MaxResponseBodyBytes: the check read only the first part of
	// it (a json check on a cut body cannot parse it). Body and json
	// checks only; absent when none.
	Cut int64 `json:"cut,omitempty"`
	// TemplateErrors counts the fails where the check's own template
	// ({{index .Vars.ids 5}} on a shorter list) failed while it ran: the
	// check then fails rather than compare its raw text. Absent when none.
	TemplateErrors int64 `json:"templateErrors,omitempty"`
}

// DataReport describes one test-data source of a run. It never holds row
// values: only the source's name, size and how it was used.
type DataReport struct {
	Step    string   `json:"step,omitempty"` // the step's name for a step's own data; absent for the run's
	Source  string   `json:"source"`         // file name (no directory) or the source's name, or "inline"
	Mode    string   `json:"mode"`
	Rows    int      `json:"rows"`
	Columns []string `json:"columns,omitempty"`
	// Used is how many rows were taken (sequential and unique; warmup
	// included). A sequential source that wrapped took more than Rows.
	Used int64 `json:"used,omitempty"`
	// Exhausted: a unique or stop-at-end source ran out of rows and ended
	// the run early (status stays completed; Note says when).
	Exhausted bool   `json:"exhausted,omitempty"`
	Note      string `json:"note,omitempty"`
}
