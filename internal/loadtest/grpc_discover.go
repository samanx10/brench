package loadtest

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	v1alphapb "google.golang.org/grpc/reflection/grpc_reflection_v1alpha"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/samanx10/brench/internal/models"
)

// GRPCMethodInfo is one method a server offers through reflection, with a
// JSON template of its request message for a form to start from.
type GRPCMethodInfo struct {
	Name      string `json:"name"`  // package.Service/Method
	Input     string `json:"input"` // request message full name
	Output    string `json:"output"`
	Template  string `json:"template"`            // protobuf JSON with every field at its zero value
	Streaming bool   `json:"streaming,omitempty"` // client, server or bidi streaming
	Kind      string `json:"kind"`                // unary, server-streaming, client-streaming or bidi-streaming
}

// GRPCDiscoverOptions says which server to ask and how to reach it.
type GRPCDiscoverOptions struct {
	Target    string // host:port
	Plaintext bool
	Insecure  bool
	Timeout   time.Duration // whole discovery; default 5 s
	// Metadata is sent with every reflection request, for servers that
	// list their methods only to authenticated clients (the same headers a
	// run sends as metadata). Never stored or echoed back.
	Metadata map[string]string
	// TLS, when set, is the client TLS config (brench grpc --list
	// --cacert/--cert/--sni/--tls-min); Insecure still applies. It is
	// cloned, never changed.
	TLS *tls.Config
}

// maxDiscoverMetadata bounds the metadata one discovery may send.
const maxDiscoverMetadata = 32

// discoverMetadata checks and lowercases discovery metadata: keys are
// HTTP/2 header names (letters, digits, - _ .), not reserved (grpc-*, or a
// :pseudo header), and values are one line.
func discoverMetadata(in map[string]string) (metadata.MD, error) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > maxDiscoverMetadata {
		return nil, &DiscoverError{"target", fmt.Sprintf("too many metadata entries (%d, max %d)", len(in), maxDiscoverMetadata)}
	}
	md := metadata.MD{}
	for k, v := range in {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" || strings.HasPrefix(key, "grpc-") || strings.Trim(key, "abcdefghijklmnopqrstuvwxyz0123456789-_.") != "" {
			return nil, &DiscoverError{"target", fmt.Sprintf("metadata key %q is not allowed: use lowercase letters, digits, - _ . and not a grpc- prefix", k)}
		}
		if strings.ContainsAny(v, "\r\n") || len(v) > 8<<10 {
			return nil, &DiscoverError{"target", fmt.Sprintf("metadata %q: the value must be one line of at most 8 KB", key)}
		}
		md.Set(key, v)
	}
	return md, nil
}

// DiscoverError is a failed discovery with a kind a caller can map to a
// status: "target" (bad or refused address), "timeout" or "reflection".
type DiscoverError struct {
	Kind string
	Msg  string
}

func (e *DiscoverError) Error() string { return e.Msg }

// Bounds on what one discovery returns.
const (
	maxDiscoverServices = 64
	maxDiscoverMethods  = 512
)

// DiscoverGRPC lists the methods of a gRPC server by server reflection (v1,
// or v1alpha on servers without v1).
// The target goes through the same private-address rule as a run, before
// the dial and again in the dialer for every IP it connects to.
func DiscoverGRPC(ctx context.Context, limits models.Limits, o GRPCDiscoverOptions) ([]GRPCMethodInfo, error) {
	target := strings.TrimSpace(o.Target)
	host, port, err := net.SplitHostPort(target)
	if err != nil || host == "" || port == "" || strings.Contains(target, "/") {
		return nil, &DiscoverError{"target", fmt.Sprintf("gRPC target %q must be host:port without a scheme or path, for example api.example.com:443", target)}
	}
	if o.Plaintext && o.Insecure {
		return nil, &DiscoverError{"target", "plaintext turns TLS off, so insecure (skip certificate checks) has nothing to do: use one of them"}
	}
	if err := checkHost(host, limits.AllowPrivate); err != nil {
		return nil, &DiscoverError{"target", err.Error()}
	}
	md, err := discoverMetadata(o.Metadata)
	if err != nil {
		return nil, err
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if md != nil {
		ctx = metadata.NewOutgoingContext(ctx, md)
	}

	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if o.TLS != nil {
		tc = o.TLS.Clone()
	}
	if o.Insecure {
		tc.InsecureSkipVerify = true //nolint:gosec // opt-in for self-signed test servers
	}
	creds := credentials.NewTLS(tc)
	if o.Plaintext {
		creds = insecure.NewCredentials()
	}
	dial := protoDialer(limits, -1)
	conn, err := grpc.NewClient("passthrough:///"+target,
		grpc.WithTransportCredentials(creds),
		grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) { return dial(ctx, "tcp", addr) }),
		grpc.WithUserAgent(UserAgent()),
		grpc.WithNoProxy(),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(16<<20)),
	)
	if err != nil {
		return nil, &DiscoverError{"target", fmt.Sprintf("grpc: %v", err)}
	}
	defer conn.Close()

	fail := func(err error) error {
		if ctx.Err() != nil || status.Code(err) == codes.DeadlineExceeded {
			return &DiscoverError{"timeout", fmt.Sprintf("the server did not answer reflection within %s (is it a gRPC server, and is plaintext right for it?)", timeout)}
		}
		var de *DiscoverError
		if errors.As(err, &de) {
			return de
		}
		msg := err.Error()
		if s, ok := status.FromError(err); ok && s.Code() != codes.Unknown {
			msg = reflectErr(err).Error()
		}
		if strings.Contains(msg, "private address") {
			return &DiscoverError{"target", msg}
		}
		return &DiscoverError{"reflection", msg}
	}

	services, err := listServices(ctx, conn)
	if err != nil {
		return nil, fail(err)
	}
	var out []GRPCMethodInfo
	for _, svc := range services {
		if strings.HasPrefix(svc, "grpc.reflection.") {
			continue
		}
		files, err := reflectFiles(ctx, conn, svc, nil)
		if err != nil {
			return nil, fail(err)
		}
		d, err := files.FindDescriptorByName(protoreflect.FullName(svc))
		if err != nil {
			continue
		}
		sd, ok := d.(protoreflect.ServiceDescriptor)
		if !ok {
			continue
		}
		ms := sd.Methods()
		for i := 0; i < ms.Len() && len(out) < maxDiscoverMethods; i++ {
			m := ms.Get(i)
			out = append(out, GRPCMethodInfo{
				Name:      svc + "/" + string(m.Name()),
				Input:     string(m.Input().FullName()),
				Output:    string(m.Output().FullName()),
				Template:  JSONTemplate(m.Input()),
				Streaming: m.IsStreamingClient() || m.IsStreamingServer(),
				Kind:      methodKind(m),
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// listServices asks reflection for the service names: v1 first, then v1alpha
// when the server does not implement v1 (older grpc-java and grpc-go servers).
func listServices(ctx context.Context, conn *grpc.ClientConn) ([]string, error) {
	raw, err := listServicesV1(ctx, conn)
	if status.Code(err) == codes.Unimplemented {
		raw, err = listServicesV1Alpha(ctx, conn)
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, s := range raw {
		if len(names) == maxDiscoverServices {
			break
		}
		names = append(names, s)
	}
	sort.Strings(names)
	return names, nil
}

func listServicesV1(ctx context.Context, conn *grpc.ClientConn) ([]string, error) {
	stream, err := reflectionpb.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.CloseSend() }()
	// io.EOF: the server already ended the stream (say, Unauthenticated);
	// its status comes from Recv.
	if err := stream.Send(&reflectionpb.ServerReflectionRequest{MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{ListServices: ""}}); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	resp, err := stream.Recv()
	if err != nil {
		return nil, err
	}
	if e := resp.GetErrorResponse(); e != nil {
		return nil, fmt.Errorf("grpc reflection: %s", e.GetErrorMessage())
	}
	var names []string
	for _, s := range resp.GetListServicesResponse().GetService() {
		names = append(names, s.GetName())
	}
	return names, nil
}

// listServicesV1Alpha uses the deprecated v1alpha service on purpose: it is
// the only one older servers offer.
//
//nolint:staticcheck // SA1019: v1alpha is deprecated but still deployed
func listServicesV1Alpha(ctx context.Context, conn *grpc.ClientConn) ([]string, error) {
	stream, err := v1alphapb.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.CloseSend() }()
	// io.EOF: the server already ended the stream (say, Unauthenticated);
	// its status comes from Recv.
	if err := stream.Send(&v1alphapb.ServerReflectionRequest{MessageRequest: &v1alphapb.ServerReflectionRequest_ListServices{ListServices: ""}}); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	resp, err := stream.Recv()
	if err != nil {
		return nil, err
	}
	if e := resp.GetErrorResponse(); e != nil {
		return nil, fmt.Errorf("grpc reflection: %s", e.GetErrorMessage())
	}
	var names []string
	for _, s := range resp.GetListServicesResponse().GetService() {
		names = append(names, s.GetName())
	}
	return names, nil
}

// JSONTemplate is a protobuf JSON object for md with every field at its
// zero value (nested messages filled to a small depth), in field order, so a
// user sees each field's JSON name and type.
func JSONTemplate(md protoreflect.MessageDescriptor) string {
	var b strings.Builder
	writeTemplate(&b, md, 0, map[protoreflect.FullName]bool{})
	return b.String()
}

func writeTemplate(b *strings.Builder, md protoreflect.MessageDescriptor, depth int, seen map[protoreflect.FullName]bool) {
	if v, ok := wellKnownTemplate(md.FullName()); ok {
		b.WriteString(v)
		return
	}
	fields := md.Fields()
	if fields.Len() == 0 || depth > 3 || seen[md.FullName()] {
		b.WriteString("{}")
		return
	}
	seen[md.FullName()] = true
	defer delete(seen, md.FullName())
	pad := strings.Repeat("  ", depth+1)
	b.WriteString("{\n")
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		fmt.Fprintf(b, "%s%q: ", pad, f.JSONName())
		switch {
		case f.IsMap():
			b.WriteString("{}")
		case f.IsList():
			b.WriteString("[]")
		default:
			writeFieldValue(b, f, depth+1, seen)
		}
		if i < fields.Len()-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString(strings.Repeat("  ", depth))
	b.WriteByte('}')
}

func writeFieldValue(b *strings.Builder, f protoreflect.FieldDescriptor, depth int, seen map[protoreflect.FullName]bool) {
	switch f.Kind() {
	case protoreflect.BoolKind:
		b.WriteString("false")
	case protoreflect.StringKind:
		b.WriteString(`""`)
	case protoreflect.BytesKind:
		b.WriteString(`""`) // base64
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		b.WriteString(`"0"`) // protobuf JSON writes 64-bit integers as strings
	case protoreflect.EnumKind:
		vals := f.Enum().Values()
		if vals.Len() > 0 {
			fmt.Fprintf(b, "%q", vals.Get(0).Name())
		} else {
			b.WriteString("0")
		}
	case protoreflect.MessageKind, protoreflect.GroupKind:
		writeTemplate(b, f.Message(), depth, seen)
	default: // 32-bit integers, floats
		b.WriteString("0")
	}
}

func wellKnownTemplate(n protoreflect.FullName) (string, bool) {
	switch n {
	case "google.protobuf.Timestamp":
		return `"1970-01-01T00:00:00Z"`, true
	case "google.protobuf.Duration":
		return `"0s"`, true
	case "google.protobuf.Struct", "google.protobuf.Any", "google.protobuf.Empty":
		return "{}", true
	case "google.protobuf.Value":
		return "null", true
	case "google.protobuf.ListValue":
		return "[]", true
	case "google.protobuf.FieldMask", "google.protobuf.StringValue", "google.protobuf.BytesValue":
		return `""`, true
	case "google.protobuf.BoolValue":
		return "false", true
	case "google.protobuf.Int64Value", "google.protobuf.UInt64Value":
		return `"0"`, true
	case "google.protobuf.Int32Value", "google.protobuf.UInt32Value", "google.protobuf.FloatValue", "google.protobuf.DoubleValue":
		return "0", true
	}
	return "", false
}
