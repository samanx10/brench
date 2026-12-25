package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
)

// The share server scrubs a raw upload again: a comparison whose base names
// .proto files, import paths and a descriptor set keeps file names only.
func TestScrubDocRedactsProtoSources(t *testing.T) {
	g := &models.GRPCConfig{Method: "a.B/C", ProtoFiles: []string{`C:\Users\someone\svc.proto`},
		ImportPaths: []string{`C:\Users\someone`}, DescriptorSet: []byte("someone-bytes")}
	run := models.FinalResult{Test: models.Test{Config: models.TestConfig{Protocol: models.ProtocolGRPC, URL: "example.com:443", GRPC: g}}}
	cmp := models.Comparison{Config: models.VsConfig{Base: run.Test.Config}, A: models.VsSide{Result: run}, B: models.VsSide{Result: run}}
	for _, d := range []share.Doc{{Kind: share.KindRun, Run: &run}, {Kind: share.KindComparison, Comparison: &cmp}} {
		b, _ := json.Marshal(scrubDoc(d))
		if strings.Contains(string(b), "someone") || strings.Contains(string(b), "descriptorSet") {
			t.Errorf("%s leaked: %s", d.Kind, b)
		}
		if !strings.Contains(string(b), `"svc.proto"`) {
			t.Errorf("%s lost the file name: %s", d.Kind, b)
		}
	}
}
