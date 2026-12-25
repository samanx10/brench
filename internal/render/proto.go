package render

import (
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

// withUnits returns c with its throughput metrics in the protocol's rate unit.
// The metric slice is copied, so the caller's comparison is not changed.
func withUnits(c models.Comparison) (models.Comparison, protowords.Words) {
	env := c.Environment
	if env == nil || env.Protocol == "" {
		if c.A.Result.Environment != nil {
			env = c.A.Result.Environment
		}
	}
	u := protowords.Of(c.Config.Base, env, nil)
	if u.IsHTTP() {
		return c, u
	}
	ms := make([]models.VsMetric, len(c.Metrics))
	copy(ms, c.Metrics)
	for i := range ms {
		if ms[i].Unit == "req/s" {
			ms[i].Unit = u.Rate
		}
	}
	c.Metrics = ms
	return c, u
}
