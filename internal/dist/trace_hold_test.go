package dist

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestHoldExemplars(t *testing.T) {
	good := models.Exemplar{TraceID: strings.Repeat("a", 32), SpanID: strings.Repeat("b", 16), Kind: models.ExemplarSlowest, LatencyMs: 5, Status: 200, Step: "login", Error: "x\x1b[31m"}
	bad := []models.Exemplar{
		{TraceID: "\x1b[2J" + strings.Repeat("a", 28), SpanID: strings.Repeat("b", 16), Kind: "slowest"},
		{TraceID: strings.Repeat("A", 32), SpanID: strings.Repeat("b", 16), Kind: "slowest"},
		{TraceID: strings.Repeat("a", 32), SpanID: strings.Repeat("b", 16), Kind: "evil"},
		{TraceID: strings.Repeat("a", 32), SpanID: strings.Repeat("b", 16), Kind: "failed", Status: 5000},
	}
	shape := &checkShape{steps: []string{"other"}}
	out := holdExemplars(append([]models.Exemplar{good}, bad...), shape)
	if len(out) != 1 || out[0].Step != "" || out[0].Error != "x[31m" {
		t.Fatalf("held %+v", out)
	}
	var many []models.Exemplar
	for range 50 {
		many = append(many, good)
	}
	if n := len(holdExemplars(many, nil)); n != maxAgentExemplars {
		t.Fatalf("kept %d", n)
	}
}
