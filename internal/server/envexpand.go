package server

import (
	"errors"
	"os"

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// getenv is os.Getenv; tests replace it.
var getenv = os.Getenv

// expandEnv fills ${env:NAME} placeholders in a submitted config when the
// operator started brench serve with --expand-env, and only for the names
// in --env-allow, and only into a config whose requests all go to hosts in
// --env-hosts (envexpand.CheckHosts, before any variable is read). Without
// --expand-env placeholders are sent as written.
func (s *Server) expandEnv(cfg *models.TestConfig) error {
	_, err := s.expandEnvRec(cfg)
	return err
}

// expandEnvRec is expandEnv returning the values it filled in (nil when
// none), so an error about the filled-in config can hide them.
func (s *Server) expandEnvRec(cfg *models.TestConfig) (*envexpand.Recorder, error) {
	if !s.config.ExpandEnv {
		return nil, nil
	}
	if envexpand.Uses(*cfg) {
		if err := envexpand.CheckHosts(*cfg, s.config.EnvHosts, envHostsFlag); err != nil {
			return nil, err
		}
	}
	rec := envexpand.Record(envexpand.Allowlist(s.config.EnvAllow, getenv, "brench serve --env-allow"))
	return rec, envexpand.Config(cfg, rec.Lookup)
}

// envHostsFlag names the setting in refusals.
const envHostsFlag = "brench serve --env-hosts"

// filledLimits is l for a run whose config was filled in: its redirects may
// only lead to --env-hosts hosts (models.Limits.EnvHosts).
func (s *Server) filledLimits(l models.Limits) models.Limits {
	l.EnvHosts = s.config.EnvHosts.String()
	return l
}

// refuseEnv: comparisons are not expanded (their results show targets and
// headers), so with --expand-env a placeholder in one is an error instead
// of being sent as written.
func (s *Server) refuseEnv(c models.VsConfig) error {
	if !s.config.ExpandEnv {
		return nil
	}
	if envexpand.Uses(c.Base) || envexpand.Has(c.TargetA) || envexpand.Has(c.TargetB) {
		return errors.New("${env:NAME} is filled for POST /api/tests only; comparisons send configs as written, so pass the values themselves")
	}
	return nil
}

// shownResult is e's result with the submitted placeholders in place of
// the values they were filled with. It is what history stores and the API
// serves, so WebSocket messages and gRPC data are sizes only (like shared
// outputs) and credentials are hidden; HTTP bodies are kept as sent.
func (s *Server) shownResult(e *loadtest.Engine) models.FinalResult {
	fr := e.FinalResult()
	fr.Test.Config = s.shownConfig(e.ID(), fr.Test.Config)
	return fr
}

// shownConfig is cfg, or the submitted config with placeholders when test
// id was expanded, with protocol payloads redacted (loadtest.RedactProtocol)
// and credentials hidden (loadtest.RedactCredentials: secret-looking
// headers, URL userinfo and query secrets; AGENTS.md principle 5).
func (s *Server) shownConfig(id string, cfg models.TestConfig) models.TestConfig {
	v, ok := s.shownConfigs.Load(id)
	if ok {
		cfg = envexpand.Save(v.(models.TestConfig)).Restore(cfg)
	}
	return loadtest.RedactCredentials(loadtest.RedactProtocol(cfg))
}
