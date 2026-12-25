package cli

import (
	"strings"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// applyData applies --data, --data-mode and --check. A config file's data
// paths are already relative to the config file (resolveConfigPaths); a
// --data path stays relative to the working directory, like every other
// flag path.
func (o runOptions) applyData(cfg *models.TestConfig) error {
	if o.set["data"] {
		if strings.TrimSpace(o.dataFile) == "" {
			return usagef("--data wants a file: a CSV with a header row, a JSON array of objects or a text file (one value per line)")
		}
		d := models.DataSource{File: o.dataFile}
		if cfg.Data != nil { // keep the file's mode and settings, swap the rows
			d = *cfg.Data
			d.File, d.Rows, d.Format, d.Name = o.dataFile, nil, "", ""
		}
		cfg.Data = &d
	}
	if o.set["data-mode"] {
		if cfg.Data == nil {
			return usagef("--data-mode needs data: add --data FILE (or data: in the config file)")
		}
		d := *cfg.Data
		d.Mode = strings.ToLower(strings.TrimSpace(o.dataMode))
		if d.Mode == "perworker" || d.Mode == "per_worker" {
			d.Mode = models.DataPerWorker
		}
		if d.Mode != models.DataSequential {
			d.OnEnd = ""
		}
		cfg.Data = &d
	}
	for _, spec := range o.checks {
		c, err := loadtest.ParseCheckFlag(spec)
		if err != nil {
			return usageError{err}
		}
		cfg.Check = append(cfg.Check, c)
	}
	return nil
}
