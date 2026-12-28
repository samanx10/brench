package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// brench ws and brench grpc: they take their own flags, build the protocol
// part of the config and hand the rest (load, output, safety flags and the
// target) to brench run, so every run flag and report works the same.

// protoFlag is one flag a protocol command owns.
type protoFlag struct {
	name  string
	value bool // takes a value
}

var wsFlags = []protoFlag{{"mode", true}, {"message", true}, {"message-file", true}, {"expect", true}, {"binary", false}, {"rate-per-conn", true}}
var grpcFlags = []protoFlag{{"method", true}, {"data", true}, {"data-file", true}, {"plaintext", false}, {"insecure", false}, {"protoset", true}, {"connections", true},
	{"proto", true}, {"import-path", true}, {"stream-messages", true}, {"stream-rate", true}, {"list", false}}

// protoAliases are other names for a command's own flags, used when the
// command has the canonical flag and not the alias itself: grpc takes
// --message for --data (ws and init call the request body --message), and
// -k for --insecure as brench run does. ws has its own --message, so it is
// not rewritten there.
var protoAliases = map[string]string{"message": "data", "message-file": "data-file", "k": "insecure"}

// repeatable flags may be given more than once (values collect, comma-joined).
var repeatable = map[string]bool{"proto": true, "import-path": true}

func protoFlagNames(fl []protoFlag) []string {
	out := make([]string, len(fl))
	for i, f := range fl {
		out[i] = f.name
	}
	return out
}

func protoCommand(protocol string) string {
	if protocol == models.ProtocolWebSocket {
		return "ws"
	}
	return protocol
}

// takeProtoFlags removes the command's own flags from args.
func takeProtoFlags(args []string, fl []protoFlag) (map[string]string, []string, error) {
	own := map[string]string{}
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") {
			rest = append(rest, arg)
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		var f *protoFlag
		for j := range fl {
			if fl[j].name == name {
				f = &fl[j]
			}
		}
		if canon, ok := protoAliases[name]; ok && f == nil {
			for j := range fl {
				if fl[j].name == canon {
					f, name = &fl[j], canon
				}
			}
		}
		if f == nil {
			rest = append(rest, arg)
			continue
		}
		switch {
		case !f.value:
			if hasVal {
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, nil, usagef("--%s takes no value (or =true/=false), got %q", name, val)
				}
				val = strconv.FormatBool(b)
			} else {
				val = "true"
			}
		case !hasVal:
			if i+1 >= len(args) {
				return nil, nil, usagef("--%s needs a value", name)
			}
			i++
			val = args[i]
		}
		if prev, dup := own[name]; dup {
			if !repeatable[name] {
				return nil, nil, usagef("--%s given twice", name)
			}
			val = prev + "," + val
		}
		own[name] = val
	}
	return own, rest, nil
}

// readValueOrFile returns own[name], or the contents of own[fileName].
func readValueOrFile(own map[string]string, name, fileName string, limit int) (string, error) {
	v, hasV := own[name]
	p, hasF := own[fileName]
	switch {
	case hasV && hasF:
		return "", usagef("use either --%s or --%s, not both", name, fileName)
	case hasF:
		st, err := os.Stat(p)
		if err != nil {
			return "", usagef("read --%s: %v", fileName, err)
		}
		if st.Size() > int64(limit) {
			return "", usagef("--%s is %d bytes, over the %d-byte limit (MAX_BODY_BYTES raises it)", fileName, st.Size(), limit)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return "", usagef("read --%s: %v", fileName, err)
		}
		return string(b), nil
	}
	return v, nil
}

func (a *App) ws(args []string) int {
	if len(args) == 0 || (len(args) == 1 && isHelpArg(args[0])) {
		a.showHelp(wsHelp)
		return ExitOK
	}
	own, rest, err := takeProtoFlags(args, wsFlags)
	if err == nil {
		var cfg models.TestConfig
		if cfg, rest, err = a.wsConfig(own, rest); err == nil {
			return a.runProto(cfg, rest, wsFlags, wsHelp)
		}
	}
	fmt.Fprintf(a.stderr, "brench ws: %v\nRun 'brench help ws' for usage.\n", err)
	return ExitUsage
}

func (a *App) wsConfig(own map[string]string, rest []string) (models.TestConfig, []string, error) {
	limits := limitsFromEnv(a.getenv)
	msg, err := readValueOrFile(own, "message", "message-file", limits.MaxBodyBytes)
	if err != nil {
		return models.TestConfig{}, nil, err
	}
	o := &models.WebSocketConfig{Mode: own["mode"], Message: msg, Expect: own["expect"], Binary: own["binary"] == "true"}
	cfg := models.TestConfig{Protocol: models.ProtocolWebSocket, WebSocket: o}
	if v, ok := own["rate-per-conn"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return cfg, nil, usagef("--rate-per-conn must be a positive number of messages per second per connection, got %q", v)
		}
		ro, err := parseRunArgs(rest, append(protoFlagNames(wsFlags), distFlagNames...)...)
		if err != nil {
			return cfg, nil, err
		}
		if ro.set["rate"] {
			return cfg, nil, usagef("use either --rate (total) or --rate-per-conn, not both")
		}
		conns := defaultConcurrency
		switch {
		case ro.set["max-in-flight"]:
			conns = ro.maxInFlight
		case ro.set["concurrency"]:
			conns = ro.concurrency
		}
		// Each connection carries one message at a time, so the connection
		// count is the in-flight cap and the total rate is per-conn x conns.
		rest = append(rest, "--rate", strconv.Itoa(n*conns), "--max-in-flight", strconv.Itoa(conns))
	}
	return cfg, rest, nil
}

func (a *App) grpc(args []string) int {
	if len(args) == 0 || (len(args) == 1 && isHelpArg(args[0])) {
		a.showHelp(grpcHelp)
		return ExitOK
	}
	own, rest, err := takeProtoFlags(args, grpcFlags)
	if err == nil && own["list"] == "true" {
		return a.grpcList(own, rest)
	}
	if err == nil {
		limits := limitsFromEnv(a.getenv)
		var data string
		if data, err = readValueOrFile(own, "data", "data-file", limits.MaxBodyBytes); err == nil {
			g := &models.GRPCConfig{Method: own["method"], Data: data, Plaintext: own["plaintext"] == "true",
				Insecure: own["insecure"] == "true", Protoset: own["protoset"]}
			if v, ok := own["connections"]; ok {
				if g.Connections, err = strconv.Atoi(v); err != nil || g.Connections < 1 {
					err = usagef("--connections must be a positive number, got %q", v)
				}
			}
			for _, f := range []struct {
				name string
				dst  *int
				what string
			}{{"stream-messages", &g.StreamMessages, "messages per stream"}, {"stream-rate", &g.StreamRate, "messages per second per stream"}} {
				if v, ok := own[f.name]; ok && err == nil {
					if *f.dst, err = strconv.Atoi(v); err != nil || *f.dst < 1 {
						err = usagef("--%s must be a positive number of %s, got %q", f.name, f.what, v)
					}
				}
			}
			g.ProtoFiles, g.ImportPaths = splitList(own["proto"]), splitList(own["import-path"])
			if err == nil && len(g.ProtoFiles) > 0 && g.Protoset != "" {
				err = usagef("use either --proto or --protoset, not both")
			}
			if err == nil && len(g.ImportPaths) > 0 && len(g.ProtoFiles) == 0 {
				err = usagef("--import-path needs --proto FILE.proto")
			}
			if err == nil {
				return a.runProto(models.TestConfig{Protocol: models.ProtocolGRPC, GRPC: g}, rest, grpcFlags, grpcHelp)
			}
		}
	}
	fmt.Fprintf(a.stderr, "brench grpc: %v\nRun 'brench help grpc' for usage.\n", err)
	return ExitUsage
}

// splitList splits a comma-joined flag value, dropping empty parts.
func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// runProto checks the run flags (so a typo of a protocol flag gets a "did
// you mean" too) and runs cfg through brench run.
func (a *App) runProto(cfg models.TestConfig, rest []string, fl []protoFlag, help string) int {
	cmd := protoCommand(cfg.Protocol)
	for _, x := range rest {
		if isHelpArg(x) && x != "help" {
			a.showHelp(help)
			return ExitOK
		}
	}
	// --no-save, --exec, --wait-for and the other loop flags are runOrDist's
	// (as for brench run); check the run flags without them.
	_, runArgs, err := takeLoopFlags(rest, false, nil)
	if err == nil {
		_, runArgs, err = splitDistFlags(runArgs)
	}
	if err == nil {
		var o runOptions
		if o, err = parseRunArgs(runArgs, protoFlagNames(fl)...); err == nil {
			switch {
			case o.configPath != "":
				err = usagef("brench %s builds the config from its flags: drop -f/--config (or use brench run -f with protocol: %s in the file)", cmd, cfg.Protocol)
			case o.set["method"] || o.set["body"] || o.set["body-file"]:
				err = usagef("-m/--method, -b/--body and --body-file are HTTP flags; see brench help %s", cmd)
			case o.printCurl || o.showSecrets:
				err = usagef("--print-curl and --show-secrets print an HTTP request as curl: use them with brench run")
			}
		}
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench %s: %v\nRun 'brench help %s' for usage.\n", cmd, err, cmd)
		return ExitUsage
	}
	a.baseConfig = &cfg
	defer func() { a.baseConfig = nil }()
	return a.runOrDist(rest)
}

const wsHelp = `Usage:
  brench ws URL [flags]          URL is ws:// or wss://

Benchmarks a WebSocket server with brench run's engine and report. The run
flags that matter most for WebSocket are below.

Modes (--mode):
  echo (default)   each of -c connections sends --message and waits for the
                   next message back. With --rate the sends follow a fixed
                   schedule and latency counts from the scheduled send time
                   (coordinated-omission corrected); service time is the round
                   trip from the real send. Without --rate each connection
                   sends its next message as soon as the reply arrives.
  connect          each iteration opens a connection (TCP, TLS, upgrade) and
                   closes it: latency is the handshake. Use --rate for a
                   fixed number of new connections per second.
  subscribe        -c connections open once (sending --message once, if set)
                   and count what the server pushes: throughput is messages
                   per second and the latency rows are the gaps between
                   messages on a connection. No --rate.

Basics (the messages):
      --mode M             echo | connect | subscribe (default echo)
      --message S          text to send (echo: every iteration; subscribe: once)
      --message-file PATH  read the message from a file
      --binary             send binary frames instead of text
      --expect S           every reply must contain S, else it counts as the
                           error "unexpected response"
  -H, --header "K: V"      header on the upgrade request, repeatable

Load shape:
  -c, --concurrency N      connections (default 10)
  -d, --duration D         how long to measure: 10s, 1m (default 10s)
  -r, --rate N             echo: messages/s in total on a fixed schedule;
                           connect: new connections per second
      --rate-per-conn N    echo: N messages/s on each connection (sets --rate to
                           N x connections and --max-in-flight to connections)
      --warmup D           run first for D, leave it out of every number

Output:
      --json PATH          write the full report (schema v2) as JSON
      --md PATH            write a Markdown summary
  -o, --output F           print json, md, html, ... to stdout (see brench help
                           run)

Safety:
      --allow-private      allow loopback and private targets (only ones you
                           own)

Every other run flag works too (--slo, --baseline, --share, --agents, ...),
except -m, -b, --body-file and -f: see brench help run.

Messages and replies are limited to MAX_BODY_BYTES and 1 MB (replies over the
limit count as "message over the size limit").

Examples:
  brench ws wss://echo.example.com/ --message ping -c 20 -d 30s
  brench ws wss://example.com/ --message ping --rate 500 -c 50 --json out.json
  brench ws wss://example.com/ --message hi --rate-per-conn 10 -c 20
  brench ws wss://feed.example.com/prices --mode subscribe -c 5 -d 1m
  brench ws wss://example.com/socket --mode connect --rate 50 -d 20s
`

const grpcHelp = `Usage:
  brench grpc HOST:PORT --method package.Service/Method [flags]
  brench grpc HOST:PORT --list [-H "key: value"] [--plaintext]

Benchmarks gRPC calls: unary, server streaming, client streaming and
bidirectional streaming (the kind comes from the method's descriptor). The
request is --data as protobuf JSON; brench finds the message types by server
reflection (grpc.reflection.v1, falling back to v1alpha), from --proto
sources or from --protoset. The run flags that matter most for gRPC are
below.

What one request is:
  unary             one call.
  server streaming  one call from the request to the end of the stream; the
                    report adds time to first message (from the intended
                    start), gaps between messages and messages/s.
  client streaming  one call: --stream-messages messages (default 10), paced
                    at --stream-rate if set, then half-close and the reply;
                    the report adds half-close-to-reply.
  bidi streaming    one round trip (send a message, read a reply) on a stream
                    each connection keeps open. --rate gives a total
                    schedule, --stream-rate N gives N round trips/s per
                    stream (-c streams); both count latency from the
                    intended send (coordinated-omission corrected).

Errors are counted by gRPC status code ("grpc Unavailable", "grpc
DeadlineExceeded", ...). statusCodes in the report stay empty: gRPC calls have
no HTTP status.

Basics (the call):
      --method M          package.Service/Method (required unless --list)
      --data JSON         request message as JSON (default: empty message);
                          --message JSON is the same
      --data-file PATH    read the request JSON from a file (or --message-file)
  -H, --header "K: V"     gRPC metadata, repeatable
      --list              list the server's methods by reflection (kind, request
                          and reply types, a JSON template) instead of running;
                          takes -H metadata, --plaintext/--insecure and
                          --allow-private

Message types (when the server has no reflection):
      --protoset FILE     FileDescriptorSet instead of reflection:
                          protoc --descriptor_set_out=FILE --include_imports
                          x.proto (or buf build -o FILE)
      --proto FILE        .proto source instead of reflection (repeatable;
                          parsed in-process, no protoc needed)
      --import-path DIR   where --proto files and their imports are found
                          (repeatable; default the current directory)

Load shape:
  -c, --concurrency N     calls in flight at once; bidi: streams (default 10)
  -d, --duration D        how long to measure: 10s, 1m (default 10s)
  -r, --rate N            calls (bidi: round trips) per second on a fixed
                          schedule
      --warmup D          run first for D, leave it out of every number
      --connections N     HTTP/2 connections the workers share (default 1, max
                          64)
      --stream-messages N client streaming: messages per call (default 10);
                          server streaming: stop after N messages; bidi:
                          reopen the stream after N round trips
      --stream-rate N     client streaming: messages/s inside a call; bidi:
                          round trips/s per stream (sets the schedule)

Connection:
      --plaintext         HTTP/2 without TLS (h2c), for local and test servers
  -k, --insecure          TLS without certificate checks (self-signed servers)

Output:
      --json PATH         write the full report (schema v2) as JSON
      --md PATH           write a Markdown summary
  -o, --output F          print json, md, html, ... to stdout (see brench help
                          run)

Safety:
      --allow-private     allow loopback and private targets (only ones you own)

Every other run flag works too (--slo, --baseline, --share, --agents, ...),
except -m, -b, --body-file and -f: see brench help run.

Examples:
  brench grpc example.com:443 --method helloworld.Greeter/SayHello -c 20 -d 30s
  brench grpc api.example.com:443 --method shop.Catalog/Get --data '{"id":7}' \
    --rate 300 -H "authorization: Bearer $TOKEN"
  brench grpc 127.0.0.1:18550 --plaintext --allow-private --rate 200 \
    --method brench.target.Target/Echo --data '{"delayMs":5}'
  brench grpc 127.0.0.1:18550 --plaintext --allow-private --rate 20 \
    --method brench.target.Target/Stream --data '{"count":20,"intervalMs":5}'
  brench grpc 127.0.0.1:18550 --plaintext --allow-private -c 10 \
    --method brench.target.Target/Chat --stream-rate 50
  brench grpc api.example.com:443 --proto api/v1/shop.proto --import-path api \
    --method shop.v1.Catalog/Get --data '{"id":7}'
`
