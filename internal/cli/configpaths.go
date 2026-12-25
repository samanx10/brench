package cli

import (
	"path/filepath"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// resolveConfigPaths makes every file path a config file names relative to
// the directory of that config file (dir), so `brench run -f conf/x.yaml`
// finds conf/ca.pem whatever the working directory is. Absolute paths (and
// rooted or drive-qualified ones on Windows) are left alone. Paths given as
// flags stay relative to the working directory, like curl's.
//
// Covered: tls.caFile, tls.certFile, tls.keyFile, grpc.protoset,
// grpc.protoFiles, grpc.importPaths and data.file (top level and every
// scenario step). protoFiles without importPaths are looked up from the
// config file's directory (before: the working directory), so their imports
// resolve next to them too.
func resolveConfigPaths(cfg *models.TestConfig, dir string) {
	if dir == "" || dir == "." {
		return
	}
	fix := func(p string) string {
		if p == "" || filepath.IsAbs(p) || filepath.VolumeName(p) != "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
			return p
		}
		return filepath.Join(dir, p)
	}
	if cfg.TLS != nil {
		t := *cfg.TLS
		t.CAFile, t.CertFile, t.KeyFile = fix(t.CAFile), fix(t.CertFile), fix(t.KeyFile)
		cfg.TLS = &t
	}
	if cfg.GRPC != nil {
		g := *cfg.GRPC
		g.Protoset = fix(g.Protoset)
		if len(g.ProtoFiles) > 0 && len(g.ImportPaths) == 0 {
			g.ImportPaths = []string{"."}
		}
		g.ProtoFiles = fixAll(g.ProtoFiles, fix)
		g.ImportPaths = fixAll(g.ImportPaths, fix)
		cfg.GRPC = &g
	}
	fixData := func(d *models.DataSource) *models.DataSource {
		if d == nil || d.File == "" {
			return d
		}
		c := *d
		c.File = fix(c.File)
		return &c
	}
	cfg.Data = fixData(cfg.Data)
	if cfg.Scenario != nil {
		sc := *cfg.Scenario
		sc.Steps = append([]models.Step(nil), sc.Steps...)
		for i := range sc.Steps {
			sc.Steps[i].Data = fixData(sc.Steps[i].Data)
		}
		cfg.Scenario = &sc
	}
}

func fixAll(list []string, fix func(string) string) []string {
	if len(list) == 0 {
		return list
	}
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = fix(p)
	}
	return out
}
