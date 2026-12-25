package loadtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

// The template is valid protobuf JSON for its message: protojson accepts it.
func TestJSONTemplateIsValidProtobufJSON(t *testing.T) {
	md := (&descriptorpb.FieldDescriptorProto{}).ProtoReflect().Descriptor()
	tpl := JSONTemplate(md)
	var m map[string]any
	if err := json.Unmarshal([]byte(tpl), &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, tpl)
	}
	if m["label"] != "LABEL_OPTIONAL" || m["name"] != "" {
		t.Errorf("enum/string defaults wrong: %v", m)
	}
	if _, ok := m["options"].(map[string]any); !ok {
		t.Errorf("nested message not filled: %v", m["options"])
	}
	if err := protojson.Unmarshal([]byte(tpl), dynamicpb.NewMessage(md)); err != nil {
		t.Fatalf("protojson refuses the template: %v\n%s", err, tpl)
	}
	// recursive types stop instead of looping
	fd := (&descriptorpb.DescriptorProto{}).ProtoReflect().Descriptor()
	if err := protojson.Unmarshal([]byte(JSONTemplate(fd)), dynamicpb.NewMessage(fd)); err != nil {
		t.Fatalf("recursive message: %v", err)
	}
}

func TestDiscoverMetadata(t *testing.T) {
	md, err := discoverMetadata(map[string]string{"Authorization": "Bearer x", "x-team.id_2": "perf"})
	if err != nil || md.Get("authorization")[0] != "Bearer x" || md.Get("x-team.id_2")[0] != "perf" {
		t.Fatalf("md %v err %v", md, err)
	}
	if md, err := discoverMetadata(nil); md != nil || err != nil {
		t.Fatalf("empty: %v %v", md, err)
	}
	many := map[string]string{}
	for i := 0; i <= maxDiscoverMetadata; i++ {
		many[fmt.Sprintf("k%d", i)] = "v"
	}
	for name, in := range map[string]map[string]string{
		"reserved": {"grpc-timeout": "1S"}, "pseudo": {":authority": "x"}, "space": {"bad key": "x"},
		"empty": {" ": "x"}, "newline": {"k": "a\r\nb"}, "too many": many,
	} {
		var de *DiscoverError
		if _, err := discoverMetadata(in); !errors.As(err, &de) || de.Kind != "target" {
			t.Errorf("%s: want a target error, got %v", name, err)
		}
	}
}
