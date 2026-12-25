package loadtest

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// validateProtocol checks the protocol fields of a config: the target (same
// private-address rule as HTTP), the mode and message sizes.
func validateProtocol(c models.TestConfig, limits models.Limits) error {
	switch c.Protocol {
	case "", models.ProtocolHTTP:
		if c.WebSocket != nil || c.GRPC != nil {
			return errors.New("websocket or grpc options are set but protocol is http: set protocol: websocket or protocol: grpc")
		}
		return nil
	case models.ProtocolWebSocket, models.ProtocolGRPC:
	default:
		return fmt.Errorf("unknown protocol %q (protocol in a config file): use http, websocket or grpc", c.Protocol)
	}
	if c.Scenario != nil && len(c.Scenario.Steps) > 0 {
		return fmt.Errorf("a %s run has no scenario: scenarios are HTTP only", c.Protocol)
	}
	if c.Protocol == models.ProtocolGRPC && c.WebSocket != nil {
		return errors.New("websocket options are set on a grpc run: remove them")
	}
	if c.Protocol == models.ProtocolWebSocket && c.GRPC != nil {
		return errors.New("grpc options are set on a websocket run: remove them")
	}
	if c.Protocol == models.ProtocolWebSocket {
		return validateWS(c, limits)
	}
	return validateGRPC(c, limits)
}

func validateWS(c models.TestConfig, limits models.Limits) error {
	if strings.TrimSpace(c.URL) == "" {
		return errors.New("URL is required: give the WebSocket address, for example wss://example.com/socket")
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Hostname() == "" {
		return fmt.Errorf("WebSocket URL %q must start with ws:// or wss:// and name a host", c.URL)
	}
	if err := checkHost(u.Hostname(), limits.AllowPrivate); err != nil {
		return err
	}
	o := models.WebSocketConfig{}
	if c.WebSocket != nil {
		o = *c.WebSocket
	}
	switch o.Mode {
	case "", models.WSModeEcho:
		if o.Message == "" {
			return errors.New("websocket echo mode needs a message to send: add --message TEXT or --message-file PATH (websocket.message in a config file)")
		}
	case models.WSModeConnect, models.WSModeSubscribe:
	default:
		return fmt.Errorf("unknown websocket mode %q (--mode, websocket.mode in a config file): use echo, connect or subscribe", o.Mode)
	}
	if o.Mode == models.WSModeSubscribe && c.RequestsPerSecond > 0 {
		return errors.New("websocket subscribe mode counts what the server sends: drop --rate (-c sets how many connections subscribe)")
	}
	if len(o.Message) > limits.MaxBodyBytes {
		return fmt.Errorf("websocket message is %d bytes, over the %d-byte limit: send a smaller message or raise MAX_BODY_BYTES", len(o.Message), limits.MaxBodyBytes)
	}
	if len(o.Expect) > limits.MaxBodyBytes {
		return errors.New("websocket expect text is over the body size limit")
	}
	return nil
}

func validateGRPC(c models.TestConfig, limits models.Limits) error {
	if c.GRPC == nil || strings.TrimSpace(c.GRPC.Method) == "" {
		return errors.New("a grpc run needs a method: --method package.Service/Method (grpc.method in a config file)")
	}
	if _, _, err := splitGRPCMethod(c.GRPC.Method); err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(strings.TrimSpace(c.URL))
	if err != nil || host == "" || port == "" {
		return fmt.Errorf("gRPC target %q must be host:port, for example api.example.com:443", c.URL)
	}
	if strings.Contains(c.URL, "/") {
		return fmt.Errorf("gRPC target %q must be host:port without a scheme or path", c.URL)
	}
	if err := checkHost(host, limits.AllowPrivate); err != nil {
		return err
	}
	if len(c.GRPC.Data) > limits.MaxBodyBytes {
		return fmt.Errorf("grpc request data is %d bytes, over the %d-byte limit: send a smaller message or raise MAX_BODY_BYTES", len(c.GRPC.Data), limits.MaxBodyBytes)
	}
	if c.GRPC.Connections < 0 || c.GRPC.Connections > maxGRPCConnections {
		return fmt.Errorf("grpc connections is %d but must be between 0 and %d (--connections, grpc.connections)", c.GRPC.Connections, maxGRPCConnections)
	}
	if c.GRPC.StreamMessages < 0 || c.GRPC.StreamMessages > maxStreamMessages {
		return fmt.Errorf("grpc streamMessages is %d but must be between 0 and %d (--stream-messages)", c.GRPC.StreamMessages, maxStreamMessages)
	}
	if c.GRPC.StreamRate < 0 || (limits.MaxRPS > 0 && c.GRPC.StreamRate > limits.MaxRPS) {
		return fmt.Errorf("grpc streamRate is %d but must be between 0 and %d messages/s (--stream-rate)", c.GRPC.StreamRate, max(limits.MaxRPS, 0))
	}
	if len(c.GRPC.DescriptorSet) > maxProtosetBytes {
		return fmt.Errorf("grpc descriptorSet is over %d MB", maxProtosetBytes>>20)
	}
	n := 0
	for _, set := range []bool{len(c.GRPC.DescriptorSet) > 0, c.GRPC.Protoset != "", len(c.GRPC.ProtoFiles) > 0} {
		if set {
			n++
		}
	}
	if n > 1 {
		return errors.New("give the gRPC message types one way: --proto, --protoset or an inline descriptorSet, not several")
	}
	if len(c.GRPC.ImportPaths) > 0 && len(c.GRPC.ProtoFiles) == 0 {
		return errors.New("--import-path is where --proto files and their imports are found: add --proto FILE.proto")
	}
	if c.GRPC.Plaintext && c.GRPC.Insecure {
		return errors.New("--plaintext turns TLS off, so --insecure (skip certificate checks) has nothing to do: use one of them")
	}
	return nil
}

// maxStreamMessages bounds GRPCConfig.StreamMessages.
const maxStreamMessages = 1_000_000

// checkHost applies the private-address rule to a host name or literal IP.
func checkHost(host string, allowPrivate bool) error {
	if allowPrivate {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && isPrivateIP(ip) {
		return &privateTargetError{host: host}
	}
	lower := strings.ToLower(host)
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") || lower == "0.0.0.0" {
		return &privateTargetError{host: host}
	}
	return checkDNSPrivate(host)
}

// CheckRemoteConfig refuses config fields that name a file on the machine
// that runs the load. A config that arrives over the network (the serve API,
// MCP tool calls, a controller talking to an agent) must not make brench read
// local files: grpc.protoset, grpc.protoFiles and grpc.importPaths are such
// paths. WebSocket and gRPC runs are allowed from those callers with inline
// data only (message, data, grpc.descriptorSet, or gRPC server reflection
// for the message types). The same goes for tls.caFile, tls.certFile and
// tls.keyFile (tls.caPem is the inline form, size-capped), and
// connection.proxy "env" is refused too (a proxy URL is allowed, behind the
// proxy guard), and so is data.file (test data comes as
// inline rows, at most MaxInlineDataRows). Resolve and connectTo destinations are
// checked by ValidateConfig under the private-address rule. Call it before
// ValidateConfig.
func CheckRemoteConfig(c models.TestConfig) error {
	return checkRemote(c, MaxInlineDataRows, MaxInlineDataBytes)
}

// CheckAgentConfig is CheckRemoteConfig for an agent: the same refusals,
// but inline data may be as large as a distributed controller sends
// (MaxAgentDataBytes, any number of rows).
func CheckAgentConfig(c models.TestConfig) error {
	return checkRemote(c, 0, MaxAgentDataBytes)
}

func checkRemote(c models.TestConfig, maxRows, maxDataBytes int) error {
	if err := checkRemoteData(c, maxRows, maxDataBytes); err != nil {
		return err
	}
	if c.GRPC != nil && strings.TrimSpace(c.GRPC.Protoset) != "" {
		return errors.New("grpc.protoset names a file on this machine and is refused from the API, MCP and agents: use server reflection, or run brench grpc --protoset locally")
	}
	if c.GRPC != nil && (len(c.GRPC.ProtoFiles) > 0 || len(c.GRPC.ImportPaths) > 0) {
		return errors.New("grpc.protoFiles and grpc.importPaths name files on this machine and are refused from the API, MCP and agents: use server reflection, or run brench grpc --proto locally")
	}
	return checkRemoteClientOptions(c)
}
