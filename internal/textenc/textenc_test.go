package textenc

import (
	"encoding/json"
	"testing"
)

func TestDecode(t *testing.T) {
	want := `{"name":"café ☕"}`
	le := []byte{0xff, 0xfe}
	be := []byte{0xfe, 0xff}
	for _, r := range want {
		if r > 0xffff {
			t.Fatal("test text must stay in the BMP")
		}
		le = append(le, byte(r), byte(r>>8))
		be = append(be, byte(r>>8), byte(r))
	}
	for _, tc := range []struct {
		name string
		in   []byte
	}{
		{"plain", []byte(want)},
		{"utf-8 bom", append([]byte{0xef, 0xbb, 0xbf}, want...)},
		{"utf-16le", le},
		{"utf-16be", be},
	} {
		got := Decode(tc.in)
		if string(got) != want {
			t.Errorf("%s: %q", tc.name, got)
		}
		var v map[string]string
		if err := json.Unmarshal(got, &v); err != nil || v["name"] != "café ☕" {
			t.Errorf("%s: json %v %v", tc.name, v, err)
		}
	}
	if got := Decode(nil); len(got) != 0 {
		t.Errorf("nil: %q", got)
	}
}
