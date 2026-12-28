package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/llm"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/mcp"
	"github.com/samanx10/brench/internal/models"
)

// The MCP tools compare_targets, benchmark_llm and check_regression are backed
// by the same packages as `brench vs`, `brench llm` and `brench gate`.
func init() {
	registerMCPBackend(func(o *mcp.Options) {
		o.Comparer = mcpComparer{version: o.Version, storePath: compare.StorePathFor(o.StorePath)}
		llmPath := ""
		if o.StorePath != "" {
			llmPath = filepath.Join(filepath.Dir(o.StorePath), "llm-runs.json")
		}
		o.LLM = mcpLLM{version: o.Version, storePath: llmPath, getenv: os.Getenv}
		o.RegressionChecker = mcpGate{}
	})
}

// mcpComparer runs a comparison with internal/compare and saves it to the
// comparison history next to the run history (compares.json), where `brench
// serve` and the web UI find it.
type mcpComparer struct {
	version   string
	storePath string
}

func (c mcpComparer) Compare(ctx context.Context, cfg models.VsConfig, limits models.Limits) (models.Comparison, error) {
	id := fmt.Sprintf("vs-%d", time.Now().UnixNano())
	runner, err := compare.New(id, cfg, limits)
	if err != nil {
		return models.Comparison{}, err
	}
	// Start stops the runner when ctx is cancelled; finished rounds are kept.
	runner.Start(ctx)
	select {
	case <-runner.Done():
	case <-ctx.Done():
		runner.Stop()
		runner.Wait()
	}
	res := redactComparison(compare.Redact(runner.Result()))
	stampComparisonVersion(&res, c.version)
	if c.storePath != "" && res.Status != models.StatusFailed {
		if err := saveComparison(c.storePath, res); err != nil {
			slog.Warn("mcp: saving comparison failed", "err", err)
		}
	}
	return res, nil
}

// stampComparisonVersion records the binary's version like `brench vs` does.
func stampComparisonVersion(res *models.Comparison, version string) {
	if res.Environment == nil || version == "" || version == "dev" {
		return
	}
	if res.Environment.BrenchVersion != "" && res.Environment.BrenchVersion != "dev" {
		return
	}
	env := *res.Environment
	env.BrenchVersion = version
	res.Environment = &env
	res.A.Result.Environment, res.B.Result.Environment = &env, &env
}

var historyMu sync.Mutex // serialises read-modify-write of the side histories

func saveComparison(path string, c models.Comparison) error {
	historyMu.Lock()
	defer historyMu.Unlock()
	st, err := compare.OpenStore(path, 1000)
	if err != nil {
		return err
	}
	return st.Save(c)
}

// mcpLLM runs an LLM sweep with internal/llm. The API key comes from the
// environment variable named by BRENCH_LLM_API_KEY_ENV (as for `brench serve`):
// an agent never passes, sees or stores a key.
type mcpLLM struct {
	version   string
	storePath string
	getenv    func(string) string
}

func (l mcpLLM) BenchmarkLLM(ctx context.Context, cfg models.LLMConfig, limits models.Limits) (models.LLMRun, error) {
	// limits carries both server keys: ALLOW_LOOPBACK allows this machine only
	if err := llm.ValidateWith(&cfg, limits); err != nil {
		return models.LLMRun{}, err
	}
	if err := llm.CheckServerLimits(cfg, limits); err != nil {
		return models.LLMRun{}, err
	}
	opt := llm.Options{AllowPrivate: limits.AllowPrivate, AllowLoopback: limits.AllowLoopback}
	key, err := llm.ServiceKey(cfg.BaseURL, l.getenv)
	if err != nil {
		return models.LLMRun{}, err
	}
	opt.APIKey = key
	run := llm.RunWithin(ctx, cfg, opt, limits)
	run.ID = fmt.Sprintf("llm-%d", run.CreatedAt.UnixNano())
	if run.Environment != nil && l.version != "" && l.version != "dev" && (run.Environment.BrenchVersion == "" || run.Environment.BrenchVersion == "dev") {
		env := *run.Environment
		env.BrenchVersion = l.version
		run.Environment = &env
	}
	if l.storePath != "" && run.Status != models.StatusFailed {
		if err := appendLLMRun(l.storePath, run); err != nil {
			slog.Warn("mcp: saving llm run failed", "err", err)
		}
	}
	return run, nil
}

// maxLLMHistory matches the server's limit for llm-runs.json.
const maxLLMHistory = 200

// appendLLMRun adds run to llm-runs.json (a JSON array, oldest first, the
// format `brench serve` reads at start-up).
func appendLLMRun(path string, run models.LLMRun) error {
	historyMu.Lock()
	defer historyMu.Unlock()
	var runs []models.LLMRun
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &runs); err != nil {
			return fmt.Errorf("%s is unreadable, not overwriting it: %w", path, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	run.Config.BaseURL = loadtest.RedactURL(run.Config.BaseURL)
	runs = append(runs, run)
	if len(runs) > maxLLMHistory {
		runs = runs[len(runs)-maxLLMHistory:]
	}
	out, err := json.Marshal(runs)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// mcpGate decides with internal/gate, the same rules as `brench gate`.
type mcpGate struct{}

func (mcpGate) CheckRegression(_ context.Context, r mcp.RegressionRequest) (any, bool, error) {
	o := gate.DefaultOptions()
	if r.MaxRegressionPct > 0 {
		o.MaxRegression = r.MaxRegressionPct / 100
	}
	rep := gate.Evaluate([]models.FinalResult{r.Baseline}, []models.FinalResult{r.Current}, o)
	return rep, !rep.Regressed, nil
}
