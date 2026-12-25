package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// History and API responses keep .proto file names only and never store
// import paths or an inline descriptor set (s7 grpc fields).
func TestShownConfigRedactsProtoSources(t *testing.T) {
	cfg := models.TestConfig{Protocol: models.ProtocolGRPC, URL: "example.com:443", GRPC: &models.GRPCConfig{
		Method: "a.B/C", Data: `{"k":"secret-data"}`, Protoset: "/home/someone/api.protoset",
		ProtoFiles: []string{"/home/someone/svc.proto"}, ImportPaths: []string{"/home/someone"}, DescriptorSet: []byte("someone-bytes"),
	}}
	got := (&Server{}).shownConfig("none", cfg)
	b, _ := json.Marshal(got)
	for _, leak := range []string{"someone", "secret-data", "importPaths", "descriptorSet"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("%q in shown config: %s", leak, b)
		}
	}
	if g := got.GRPC; g.Protoset != "api.protoset" || len(g.ProtoFiles) != 1 || g.ProtoFiles[0] != "svc.proto" {
		t.Errorf("names not kept: %+v", g)
	}
}
