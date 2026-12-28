package cli

import (
	"testing"
)

// TestVarsInProtocolPayloads: vars are filled into websocket.message,
// websocket.expect and grpc.data when the file is loaded, as they are into
// an HTTP body. They used to be sent as the raw {{.Vars.x}} text.
func TestVarsInProtocolPayloads(t *testing.T) {
	ws, err := loadText(t, "protocol: websocket\nurl: wss://a.example/ws\nvars: {room: r1}\n"+
		"websocket: {message: '{\"join\":\"{{.Vars.room}}\"}', expect: '{{.Vars.room}}'}\n", loadOptions{})
	if err != nil || ws.WebSocket == nil || ws.WebSocket.Message != `{"join":"r1"}` || ws.WebSocket.Expect != "r1" {
		t.Fatalf("websocket: %v %+v", err, ws.WebSocket)
	}
	g, err := loadText(t, "protocol: grpc\nurl: a.example:443\nvars: {id: \"42\"}\n"+
		"grpc: {method: pkg.Svc/Get, data: '{\"id\":\"{{.Vars.id}}\"}'}\n", loadOptions{})
	if err != nil || g.GRPC == nil || g.GRPC.Data != `{"id":"42"}` {
		t.Fatalf("grpc: %v %+v", err, g.GRPC)
	}
}
