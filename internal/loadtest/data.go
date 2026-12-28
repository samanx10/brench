package loadtest

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/samanx10/brench/internal/models"
)

// Test data. A DataSet is loaded once, before the run's clock starts, into
// one compact table: rows of strings that share their record's storage, so
// a 100 MB CSV costs about its size plus ~40 bytes a row. During the run a
// worker picks a row index (dataSource.next) and copies the row's values
// into its own reusable map, which templates read as {{.Data.<column>}}:
// no allocation per request.

// Limits on test data.
const (
	// MaxDataFileBytes caps a data file brench run reads.
	MaxDataFileBytes = 1 << 30
	// MaxInlineDataRows and MaxInlineDataBytes cap inline rows from the
	// serve API and MCP (CheckRemoteConfig).
	MaxInlineDataRows  = 10_000
	MaxInlineDataBytes = 1 << 20
	// MaxAgentDataBytes caps the rows a distributed controller sends one
	// agent (CheckAgentConfig); the run message must fit the protocol's
	// 16 MiB control line.
	MaxAgentDataBytes = 12 << 20
	// maxDataLine bounds one line of a text data file.
	maxDataLine = 1 << 20
)

// DataSet is a loaded table of test data.
type DataSet struct {
	name string     // file name (no directory) or "inline"
	cols []string   // column names, in file order (CSV) or sorted (JSON, inline)
	rows [][]string // rows[i][j] is column j of row i
}

// Len is the number of rows.
func (d *DataSet) Len() int { return len(d.rows) }

// Columns are the column names.
func (d *DataSet) Columns() []string { return d.cols }

// DataSets holds loaded data files by the File value they were loaded for.
type DataSets map[string]*DataSet

// LoadDataSets reads every data file cfg names (the run's and each step's).
// It is for brench run on the user's own machine: the serve API, MCP and
// agents never read a data file (CheckRemoteConfig refuses them).
func LoadDataSets(cfg models.TestConfig) (DataSets, error) {
	out := DataSets{}
	load := func(d *models.DataSource, at string) error {
		if d == nil || d.File == "" || out[d.File] != nil {
			return nil
		}
		ds, err := LoadDataFile(d.File, d.Format)
		if err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		out[d.File] = ds
		return nil
	}
	if err := load(cfg.Data, "data"); err != nil {
		return nil, err
	}
	if cfg.Scenario != nil {
		for i := range cfg.Scenario.Steps {
			if err := load(cfg.Scenario.Steps[i].Data, fmt.Sprintf("scenario.steps[%d].data", i)); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// dataFormat is the format of a data file: format if set, else the extension.
func dataFormat(path, format string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".csv":
			f = "csv"
		case ".tsv":
			f = "tsv"
		case ".json":
			f = "json"
		default:
			f = "text"
		}
	}
	switch f {
	case "csv", "tsv", "json", "text":
		return f, nil
	case "txt", "lines":
		return "text", nil
	}
	return "", fmt.Errorf("data format %q is not known: use csv, tsv, json or text", format)
}

// LoadDataFile reads one data file. CSV and TSV need a header row (the
// column names); JSON is an array of objects (or of plain values, column
// "value"); text is one row per non-empty line, column "line".
func LoadDataFile(path, format string) (*DataSet, error) {
	f, err := dataFormat(path, format)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("data file %s not found: paths in a config file are relative to the config file", path)
		}
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	defer file.Close()
	if st, err := file.Stat(); err == nil && st.IsDir() {
		// reading it would fail with "Incorrect function." on Windows
		return nil, fmt.Errorf("data file %s is a directory: give the path of a file inside it", path)
	}
	if st, err := file.Stat(); err == nil && st.Size() > MaxDataFileBytes {
		return nil, fmt.Errorf("data file %s is %d MiB, over the %d MiB limit", path, st.Size()>>20, MaxDataFileBytes>>20)
	}
	r := bufio.NewReaderSize(io.LimitReader(file, MaxDataFileBytes+1), 64<<10)
	// Notepad and Excel start UTF-8 text with a byte order mark: drop it
	// for every format, or the first column name or line keeps it
	if b, _ := r.Peek(3); string(b) == "\xef\xbb\xbf" {
		_, _ = r.Discard(3)
	} else if b, _ := r.Peek(2); string(b) == "\xff\xfe" || string(b) == "\xfe\xff" {
		return nil, fmt.Errorf("data file %s is UTF-16 text (Excel's \"Unicode Text\", Windows PowerShell's > or Out-File): save it as UTF-8", path)
	}
	var ds *DataSet
	switch f {
	case "csv", "tsv":
		ds, err = readCSV(r, f == "tsv")
	case "json":
		ds, err = readJSONRows(r)
	default:
		ds, err = readLines(r)
	}
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	if len(ds.rows) == 0 {
		return nil, fmt.Errorf("data file %s has no rows", path)
	}
	ds.name = filepath.Base(path)
	return ds, nil
}

func readCSV(r *bufio.Reader, tab bool) (*DataSet, error) {
	cr := csv.NewReader(r)
	if tab {
		cr.Comma = '\t'
	}
	cr.ReuseRecord = false // each record's fields share one string: keep them
	head, err := cr.Read()
	if err == io.EOF {
		return nil, errors.New("empty file: the first row must name the columns")
	}
	if err != nil {
		return nil, err
	}
	cols := make([]string, len(head))
	for i, h := range head {
		cols[i] = strings.TrimSpace(h)
	}
	if err := checkColumns(cols); err != nil {
		return nil, fmt.Errorf("header row: %w", err)
	}
	ds := &DataSet{cols: cols}
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err // csv errors name the line
		}
		ds.rows = append(ds.rows, rec)
	}
	return ds, nil
}

func readLines(r *bufio.Reader) (*DataSet, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxDataLine)
	ds := &DataSet{cols: []string{"line"}}
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		ds.rows = append(ds.rows, []string{line})
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, fmt.Errorf("a line is longer than %d bytes", maxDataLine)
		}
		return nil, err
	}
	return ds, nil
}

// readJSONRows streams a JSON array, one element at a time.
func readJSONRows(r io.Reader) (*DataSet, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("want a JSON array of objects: %w", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, errors.New("want a JSON array of objects, such as [{\"email\": \"a@example.com\"}]")
	}
	var objs []map[string]string
	var scalars []string
	for dec.More() {
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		if m, ok := v.(map[string]any); ok {
			row := make(map[string]string, len(m))
			for k, x := range m {
				if x != nil {
					row[k] = jsonString(x)
				}
			}
			objs = append(objs, row)
			continue
		}
		if v == nil {
			continue
		}
		scalars = append(scalars, jsonString(v))
	}
	if len(objs) > 0 && len(scalars) > 0 {
		return nil, errors.New("the array mixes objects and plain values: use one kind")
	}
	if len(scalars) > 0 {
		ds := &DataSet{cols: []string{"value"}}
		for _, s := range scalars {
			ds.rows = append(ds.rows, []string{s})
		}
		return ds, nil
	}
	return dataSetFromRows(objs)
}

// dataSetFromRows builds a table from rows of column -> value. Columns are
// every key any row has, sorted; a row without a column has "" there.
func dataSetFromRows(rows []map[string]string) (*DataSet, error) {
	seen := map[string]bool{}
	var cols []string
	for _, r := range rows {
		for k := range r {
			if !seen[k] {
				seen[k] = true
				cols = append(cols, k)
			}
		}
	}
	sort.Strings(cols)
	if err := checkColumns(cols); err != nil {
		return nil, err
	}
	ds := &DataSet{name: "inline", cols: cols, rows: make([][]string, 0, len(rows))}
	for _, r := range rows {
		vals := make([]string, len(cols))
		for j, c := range cols {
			vals[j] = r[c]
		}
		ds.rows = append(ds.rows, vals)
	}
	return ds, nil
}

func checkColumns(cols []string) error {
	seen := map[string]bool{}
	for i, c := range cols {
		if c == "" {
			return fmt.Errorf("column %d has no name", i+1)
		}
		if seen[c] {
			return fmt.Errorf("column %q appears twice", c)
		}
		seen[c] = true
	}
	return nil
}

// InlineRows returns the rows as column -> value maps, every of-th row
// from index (of <= 1: all rows), for a distributed controller to send.
func (d *DataSet) InlineRows(index, of int) []map[string]string {
	if of < 1 {
		of, index = 1, 0
	}
	out := make([]map[string]string, 0, len(d.rows)/of+1)
	for i := index; i < len(d.rows); i += of {
		m := make(map[string]string, len(d.cols))
		for j, c := range d.cols {
			if v := d.rows[i][j]; v != "" {
				m[c] = v
			}
		}
		out = append(out, m)
	}
	return out
}

// dataMode is d's mode with the default applied.
func dataMode(d *models.DataSource) string {
	if d.Mode == "" {
		return models.DataSequential
	}
	return d.Mode
}

// validateData checks one data source of a config.
func validateData(d *models.DataSource, at string) error {
	if d == nil {
		return nil
	}
	switch dataMode(d) {
	case models.DataSequential, models.DataRandom, models.DataUnique, models.DataPerWorker:
	default:
		return fmt.Errorf("%s: mode %q is not known: use sequential (rows in order, shared by all workers), random, unique (each row once, then the run ends) or per-worker (worker i uses row i)", at, d.Mode)
	}
	switch d.OnEnd {
	case "", models.DataOnEndWrap, models.DataOnEndStop:
	default:
		return fmt.Errorf("%s: onEnd %q is not known: use wrap (start again at the first row) or stop (end the run)", at, d.OnEnd)
	}
	if d.OnEnd != "" && dataMode(d) != models.DataSequential {
		return fmt.Errorf("%s: onEnd applies to sequential data only (unique always stops; random and per-worker never run out)", at)
	}
	hasFile, hasRows := strings.TrimSpace(d.File) != "", len(d.Rows) > 0
	switch {
	case hasFile && hasRows:
		return fmt.Errorf("%s: give either file or rows, not both", at)
	case !hasFile && !hasRows:
		if d.RowCount > 0 {
			return fmt.Errorf("%s: this config came from a stored or shared report, which keeps only the row count (%d rows): give the rows again (file or rows)", at, d.RowCount)
		}
		return fmt.Errorf("%s: needs a file (CSV, JSON or text) or inline rows", at)
	}
	if hasFile {
		if _, err := dataFormat(d.File, d.Format); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
	}
	for i, r := range d.Rows {
		if len(r) == 0 {
			return fmt.Errorf("%s: rows[%d] is empty", at, i)
		}
		for k := range r {
			if k == "" {
				return fmt.Errorf("%s: rows[%d] has a column with no name", at, i)
			}
		}
	}
	return nil
}

// validateDataConfig checks the run's and every step's data.
func validateDataConfig(c models.TestConfig) error {
	has := c.Data != nil
	if err := validateData(c.Data, "data"); err != nil {
		return err
	}
	if c.Scenario != nil {
		for i := range c.Scenario.Steps {
			d := c.Scenario.Steps[i].Data
			has = has || d != nil
			if err := validateData(d, fmt.Sprintf("scenario.steps[%d].data", i)); err != nil {
				return err
			}
		}
	}
	if has && protocolName(c) != "" {
		return errors.New("data feeds HTTP requests only (templates in url, headers and body); WebSocket and gRPC runs do not read it")
	}
	return nil
}

// inlineDataBytes is the size of d's inline rows (keys and values).
func inlineDataBytes(d *models.DataSource) int {
	n := 0
	for _, r := range d.Rows {
		for k, v := range r {
			n += len(k) + len(v)
		}
	}
	return n
}

// checkRemoteData refuses data files and caps inline rows.
func checkRemoteData(c models.TestConfig, maxRows, maxBytes int) error {
	total := 0
	check := func(d *models.DataSource, at string) error {
		if d == nil {
			return nil
		}
		if strings.TrimSpace(d.File) != "" {
			return fmt.Errorf("%s.file names a file on this machine and is refused from the API, MCP and agents: send the rows inline (%s.rows, at most %d), or run brench run --data locally", at, at, MaxInlineDataRows)
		}
		if maxRows > 0 && len(d.Rows) > maxRows {
			return fmt.Errorf("%s.rows has %d rows, over the %d-row limit for the API and MCP: run brench run --data FILE locally for bigger data", at, len(d.Rows), maxRows)
		}
		total += inlineDataBytes(d)
		return nil
	}
	if err := check(c.Data, "data"); err != nil {
		return err
	}
	if c.Scenario != nil {
		for i := range c.Scenario.Steps {
			if err := check(c.Scenario.Steps[i].Data, fmt.Sprintf("scenario.steps[%d].data", i)); err != nil {
				return err
			}
		}
	}
	if total > maxBytes {
		return fmt.Errorf("inline data is %d KiB, over the %d KiB limit", total>>10, maxBytes>>10)
	}
	return nil
}

// HasData reports whether c uses test data or response checks, which an
// agent must understand (dist.CapData).
func HasData(c models.TestConfig) bool {
	if c.Data != nil || len(c.Check) > 0 {
		return true
	}
	if c.Scenario != nil {
		for _, st := range c.Scenario.Steps {
			if st.Data != nil || len(st.Check) > 0 {
				return true
			}
		}
	}
	return false
}

// InlineDataFiles replaces every data file in c with its rows (loaded from
// sets, see LoadDataSets) so the config can travel to agents: Name keeps
// the file name for reports, File is cleared.
func InlineDataFiles(c models.TestConfig, sets DataSets) (models.TestConfig, error) {
	conv := func(d *models.DataSource) (*models.DataSource, error) {
		if d == nil || d.File == "" {
			return d, nil
		}
		ds := sets[d.File]
		if ds == nil {
			return nil, fmt.Errorf("data file %s was not loaded", d.File)
		}
		n := *d
		n.Name, n.File, n.Format = d.Label(), "", ""
		n.Rows = ds.InlineRows(0, 1)
		return &n, nil
	}
	var err error
	if c.Data, err = conv(c.Data); err != nil {
		return c, err
	}
	if c.Scenario != nil {
		sc := *c.Scenario
		sc.Steps = slices.Clone(sc.Steps)
		for i := range sc.Steps {
			if sc.Steps[i].Data, err = conv(sc.Steps[i].Data); err != nil {
				return c, err
			}
		}
		c.Scenario = &sc
	}
	return c, nil
}

// PartitionData returns agent index's part of c's inline data in a run of
// of agents. Sequential and unique rows are dealt out (row i to agent i %
// of), so no row is used by two agents; random and per-worker data go to
// every agent whole, per-worker with workerOffset (the run-wide index of
// the agent's first worker). Unique data needs at least one row per agent.
func PartitionData(c models.TestConfig, index, of, workerOffset int) (models.TestConfig, error) {
	part := func(d *models.DataSource, at string) (*models.DataSource, error) {
		if d == nil || of <= 1 && workerOffset == 0 {
			return d, nil
		}
		n := *d
		switch dataMode(d) {
		case models.DataSequential, models.DataUnique:
			if len(d.Rows) < of {
				if dataMode(d) == models.DataUnique {
					return nil, fmt.Errorf("%s: unique data has %d rows for %d agents: each agent needs at least one row (use fewer agents or more rows)", at, len(d.Rows), of)
				}
				n.Rows = []map[string]string{d.Rows[index%len(d.Rows)]}
				return &n, nil
			}
			n.Rows = make([]map[string]string, 0, len(d.Rows)/of+1)
			for i := index; i < len(d.Rows); i += of {
				n.Rows = append(n.Rows, d.Rows[i])
			}
		case models.DataPerWorker:
			n.WorkerOffset = workerOffset
		}
		return &n, nil
	}
	var err error
	if c.Data, err = part(c.Data, "data"); err != nil {
		return c, err
	}
	if c.Scenario != nil {
		sc := *c.Scenario
		sc.Steps = slices.Clone(sc.Steps)
		for i := range sc.Steps {
			if sc.Steps[i].Data, err = part(sc.Steps[i].Data, fmt.Sprintf("scenario.steps[%d].data", i)); err != nil {
				return c, err
			}
		}
		c.Scenario = &sc
	}
	return c, nil
}

// redactData keeps a data source's shape and drops its values: the file
// name only, the row count and the column names; rows keep only Public
// columns (and are dropped when no column is public).
func redactData(d *models.DataSource) *models.DataSource {
	if d == nil {
		return nil
	}
	n := *d
	if n.File != "" {
		n.File = fileName(n.File)
	}
	if len(d.Rows) > 0 {
		n.RowCount = len(d.Rows)
		if len(n.Columns) == 0 {
			if ds, err := dataSetFromRows(d.Rows); err == nil {
				n.Columns = ds.cols
			}
		}
		n.Rows = nil
		if len(d.Public) > 0 {
			for _, r := range d.Rows {
				kept := map[string]string{}
				for _, c := range d.Public {
					if v, ok := r[c]; ok {
						kept[c] = v
					}
				}
				n.Rows = append(n.Rows, kept)
			}
		}
	}
	n.WorkerOffset = 0
	return &n
}

// RedactData applies redactData to c's run and step data.
func RedactData(c models.TestConfig) models.TestConfig {
	c.Data = redactData(c.Data)
	if c.Scenario != nil {
		has := false
		for _, st := range c.Scenario.Steps {
			has = has || st.Data != nil
		}
		if has {
			sc := *c.Scenario
			sc.Steps = slices.Clone(sc.Steps)
			for i := range sc.Steps {
				sc.Steps[i].Data = redactData(sc.Steps[i].Data)
			}
			c.Scenario = &sc
		}
	}
	return c
}

// dataSource is one data source of a running plan. Senders read set and
// the settings; cursor and exhausted are shared.
type dataSource struct {
	set    *DataSet
	mode   string
	stop   bool // sequential with onEnd: stop, or unique
	offset int  // per-worker: WorkerOffset
	step   string
	cursor atomic.Int64 // sequential and unique: next row
}

// next picks the row index for a worker; ok is false when the rows are
// used up (stop and unique).
func (d *dataSource) next(s *sender) (int, bool) {
	n := len(d.set.rows)
	if n == 0 {
		return 0, false
	}
	switch d.mode {
	case models.DataRandom:
		return s.rng.IntN(n), true
	case models.DataPerWorker:
		return (d.offset + s.idx) % n, true
	}
	k := d.cursor.Add(1) - 1
	if k >= int64(n) {
		if d.stop {
			return 0, false
		}
		k %= int64(n)
	}
	return int(k), true
}

// used is how many rows were taken (sequential and unique).
func (d *dataSource) used() int64 {
	switch d.mode {
	case models.DataSequential, models.DataUnique:
		u := d.cursor.Load()
		if d.stop {
			u = min(u, int64(len(d.set.rows)))
		}
		return u
	}
	return 0
}

// newDataSource prepares d for a run, taking a loaded file from sets.
func newDataSource(d *models.DataSource, sets DataSets, at string) (*dataSource, error) {
	var set *DataSet
	switch {
	case d.File != "":
		set = sets[d.File]
		if set == nil {
			return nil, fmt.Errorf("%s: data file %s was not loaded: data files are read by brench run on this machine only (send rows inline to the API, MCP and agents)", at, d.File)
		}
	default:
		var err error
		if set, err = dataSetFromRows(d.Rows); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		set.name = d.Label()
	}
	mode := dataMode(d)
	return &dataSource{
		set: set, mode: mode, offset: d.WorkerOffset,
		stop: mode == models.DataUnique || d.OnEnd == models.DataOnEndStop,
	}, nil
}

// report describes the source after (or during) the run.
func (d *dataSource) report() models.DataReport {
	r := models.DataReport{Step: d.step, Source: d.set.name, Mode: d.mode, Rows: len(d.set.rows), Columns: d.set.cols, Used: d.used()}
	if d.stop && d.cursor.Load() > int64(len(d.set.rows)) {
		r.Exhausted = true
	}
	return r
}
