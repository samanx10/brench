package loadtest

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bufbuild/protocompile"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/metadata"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	v1alphapb "google.golang.org/grpc/reflection/grpc_reflection_v1alpha"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
)

// The gRPC client: unary calls to one method, with the request built once
// from JSON (protojson into a dynamic message, from descriptors found by
// server reflection or a protoset file) and sent as pre-encoded bytes. The
// reply is read as bytes and not decoded: a load generator should not spend
// its CPU on decoding replies nobody looks at.
type grpcClient struct {
	conns   []*grpc.ClientConn
	method  string // "/pkg.Service/Method"
	kind    string // models.GRPCUnary, GRPCServerStream, ...
	req     []byte
	md      metadata.MD
	timeout time.Duration
	// streaming
	streamMsgs int // see models.GRPCConfig.StreamMessages
	streamRate int // client streaming: messages per second inside a call

	mu       sync.Mutex
	sessions []*grpcSession
}

// maxGRPCConnections bounds GRPCConfig.Connections.
const maxGRPCConnections = 64

func newGRPCClient(e *Engine, cfg models.TestConfig) (*grpcClient, error) {
	g := cfg.GRPC
	if g == nil {
		return nil, errors.New("grpc: method is required (--method package.Service/Method)")
	}
	svc, meth, err := splitGRPCMethod(g.Method)
	if err != nil {
		return nil, err
	}
	var creds credentials.TransportCredentials
	switch {
	case g.Plaintext:
		creds = insecure.NewCredentials()
	case e.tlsConfig != nil:
		creds = credentials.NewTLS(e.tlsConfig.Clone())
	default:
		creds = credentials.NewTLS(&tls.Config{InsecureSkipVerify: g.Insecure, MinVersion: tls.VersionTLS12}) //nolint:gosec // opt-in for self-signed test servers
	}
	dials := e.dialRate
	if dials == 0 {
		dials = cfg.MaxDialsPerSec
	}
	dial := e.transportOpts.wrapDial(protoDialer(e.limits, dials))
	limit := int(e.limits.MaxResponseBodyBytes)
	if limit <= 0 {
		limit = 1 << 20
	}
	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) { return dial(ctx, "tcp", addr) }),
		grpc.WithUserAgent(UserAgent()),
		grpc.WithNoProxy(),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(limit), grpc.MaxCallSendMsgSize(max(e.limits.MaxBodyBytes, 1<<20))),
	}
	n := min(max(g.Connections, 1), maxGRPCConnections)
	c := &grpcClient{method: "/" + svc + "/" + meth, timeout: time.Duration(cfg.TimeoutSeconds) * time.Second,
		streamMsgs: g.StreamMessages, streamRate: g.StreamRate}
	for range n {
		// passthrough: the address goes to our dialer as typed, and the
		// dialer's Control check sees every IP it really connects to.
		conn, err := grpc.NewClient("passthrough:///"+cfg.URL, opts...)
		if err != nil {
			c.close()
			return nil, fmt.Errorf("grpc: %v", err)
		}
		c.conns = append(c.conns, conn)
	}
	if len(cfg.Headers) > 0 {
		c.md = metadata.MD{}
		for k, v := range cfg.Headers {
			c.md.Set(strings.ToLower(k), v)
		}
	}

	ctx, cancel := context.WithTimeout(e.ctx, c.timeout)
	defer cancel()
	var files *protoregistry.Files
	if hasLocalDescriptors(g) {
		files, err = localFiles(ctx, g)
	} else {
		files, err = reflectFiles(ctx, c.conns[0], svc, c.md)
	}
	if err != nil {
		c.close()
		return nil, err
	}
	md, err := findMethod(files, svc, meth)
	if err != nil {
		c.close()
		return nil, err
	}
	c.kind = methodKind(md)
	if err := checkStreamOptions(c.kind, g); err != nil {
		c.close()
		return nil, err
	}
	if c.kind == models.GRPCClientStream && c.streamMsgs == 0 {
		c.streamMsgs = defaultClientStreamMessages
	}
	msg := dynamicpb.NewMessage(md.Input())
	if strings.TrimSpace(g.Data) != "" {
		if err := (protojson.UnmarshalOptions{Resolver: dynamicpb.NewTypes(files)}).Unmarshal([]byte(g.Data), msg); err != nil {
			c.close()
			return nil, fmt.Errorf("grpc: --data does not match %s: %v", md.Input().FullName(), err)
		}
	}
	if c.req, err = proto.Marshal(msg); err != nil {
		c.close()
		return nil, fmt.Errorf("grpc: encode request: %v", err)
	}
	return c, nil
}

// splitGRPCMethod accepts package.Service/Method and package.Service.Method.
func splitGRPCMethod(m string) (svc, meth string, err error) {
	m = strings.TrimPrefix(strings.TrimSpace(m), "/")
	if i := strings.LastIndex(m, "/"); i >= 0 {
		svc, meth = m[:i], m[i+1:]
	} else if i := strings.LastIndex(m, "."); i >= 0 {
		svc, meth = m[:i], m[i+1:]
	}
	if svc == "" || meth == "" {
		return "", "", fmt.Errorf("grpc: method %q must be package.Service/Method (--method, grpc.method in a config file)", m)
	}
	return svc, meth, nil
}

func findMethod(files *protoregistry.Files, svc, meth string) (protoreflect.MethodDescriptor, error) {
	d, err := files.FindDescriptorByName(protoreflect.FullName(svc))
	if err != nil {
		return nil, fmt.Errorf("grpc: service %s not found", svc)
	}
	sd, ok := d.(protoreflect.ServiceDescriptor)
	if !ok {
		return nil, fmt.Errorf("grpc: %s is not a service", svc)
	}
	md := sd.Methods().ByName(protoreflect.Name(meth))
	if md == nil {
		return nil, fmt.Errorf("grpc: service %s has no method %s", svc, meth)
	}
	return md, nil
}

// methodKind is the call kind of a method descriptor.
func methodKind(md protoreflect.MethodDescriptor) string {
	switch {
	case md.IsStreamingClient() && md.IsStreamingServer():
		return models.GRPCBidi
	case md.IsStreamingClient():
		return models.GRPCClientStream
	case md.IsStreamingServer():
		return models.GRPCServerStream
	}
	return models.GRPCUnary
}

// defaultClientStreamMessages is how many messages a client-streaming call
// sends when --stream-messages is not set.
const defaultClientStreamMessages = 10

// checkStreamOptions refuses stream options the method kind has no use for,
// so a flag is never silently ignored.
func checkStreamOptions(kind string, g *models.GRPCConfig) error {
	if kind == models.GRPCUnary && (g.StreamMessages != 0 || g.StreamRate != 0) {
		return fmt.Errorf("grpc: %s is a unary method: --stream-messages and --stream-rate are for streaming methods", strings.TrimPrefix(g.Method, "/"))
	}
	if kind == models.GRPCServerStream && g.StreamRate != 0 {
		return errors.New("grpc: --stream-rate paces what the client sends; on a server-streaming method the server sets the pace (use --stream-messages to stop after N messages)")
	}
	return nil
}

// maxProtosetBytes bounds a protoset file and an inline descriptor set.
const maxProtosetBytes = 16 << 20

func hasLocalDescriptors(g *models.GRPCConfig) bool {
	return len(g.DescriptorSet) > 0 || g.Protoset != "" || len(g.ProtoFiles) > 0
}

// localFiles builds the registry from the inline set, the .proto files or
// the protoset, in that order of preference.
func localFiles(ctx context.Context, g *models.GRPCConfig) (*protoregistry.Files, error) {
	switch {
	case len(g.DescriptorSet) > 0:
		var set descriptorpb.FileDescriptorSet
		if err := proto.Unmarshal(g.DescriptorSet, &set); err != nil {
			return nil, fmt.Errorf("grpc: descriptorSet is not a FileDescriptorSet: %v", err)
		}
		return filesFrom(set.File)
	case len(g.ProtoFiles) > 0:
		fds, err := compileProtos(ctx, g.ProtoFiles, g.ImportPaths)
		if err != nil {
			return nil, err
		}
		return filesFrom(fds)
	}
	return loadProtoset(g.Protoset)
}

// InlineDescriptors returns cfg with --proto/--protoset turned into an
// inline DescriptorSet and the file paths removed, for sending the config
// to machines that must not read local paths (distributed agents).
func InlineDescriptors(ctx context.Context, cfg models.TestConfig) (models.TestConfig, error) {
	g := cfg.GRPC
	if g == nil || len(g.DescriptorSet) > 0 || (g.Protoset == "" && len(g.ProtoFiles) == 0) {
		return cfg, nil
	}
	var fds []*descriptorpb.FileDescriptorProto
	if len(g.ProtoFiles) > 0 {
		var err error
		if fds, err = compileProtos(ctx, g.ProtoFiles, g.ImportPaths); err != nil {
			return cfg, err
		}
	} else {
		files, err := loadProtoset(g.Protoset)
		if err != nil {
			return cfg, err
		}
		files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
			fds = append(fds, protodesc.ToFileDescriptorProto(fd))
			return true
		})
	}
	b, err := proto.Marshal(&descriptorpb.FileDescriptorSet{File: fds})
	if err != nil {
		return cfg, fmt.Errorf("grpc: encode descriptors: %v", err)
	}
	if len(b) > maxProtosetBytes {
		return cfg, fmt.Errorf("grpc: descriptors are over %d MB", maxProtosetBytes>>20)
	}
	ng := *g
	ng.DescriptorSet, ng.Protoset, ng.ProtoFiles, ng.ImportPaths = b, "", nil, nil
	cfg.GRPC = &ng
	return cfg, nil
}

// compileProtos parses .proto sources with protocompile (pure Go, no protoc).
// Files are found through importPaths (default: the current directory);
// google/protobuf/* imports come from the standard set built in.
func compileProtos(ctx context.Context, names, importPaths []string) ([]*descriptorpb.FileDescriptorProto, error) {
	rel := make([]string, len(names))
	for i, n := range names {
		rel[i] = relToImportPath(n, importPaths)
	}
	c := protocompile.Compiler{
		Resolver:       protocompile.WithStandardImports(&protocompile.SourceResolver{ImportPaths: importPaths}),
		SourceInfoMode: protocompile.SourceInfoNone,
	}
	out, err := c.Compile(ctx, rel...)
	if err != nil {
		return nil, fmt.Errorf("grpc: --proto: %v (set --import-path to the directory imports are relative to)", err)
	}
	seen := map[string]bool{}
	var fds []*descriptorpb.FileDescriptorProto
	var add func(fd protoreflect.FileDescriptor)
	add = func(fd protoreflect.FileDescriptor) {
		if seen[fd.Path()] {
			return
		}
		seen[fd.Path()] = true
		imps := fd.Imports()
		for i := 0; i < imps.Len(); i++ {
			add(imps.Get(i).FileDescriptor)
		}
		fds = append(fds, protodesc.ToFileDescriptorProto(fd))
	}
	for _, f := range out {
		add(f)
	}
	return fds, nil
}

// relToImportPath makes a file given as a path under one of the import
// paths relative to it, so `--proto api/v1/x.proto --import-path api` works.
func relToImportPath(name string, importPaths []string) string {
	for _, ip := range importPaths {
		if r, err := filepath.Rel(ip, name); err == nil && !strings.HasPrefix(r, "..") && !filepath.IsAbs(r) {
			return filepath.ToSlash(r)
		}
	}
	return filepath.ToSlash(name)
}

func loadProtoset(path string) (*protoregistry.Files, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("grpc: read --protoset: %v", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxProtosetBytes+1))
	if err != nil {
		return nil, fmt.Errorf("grpc: read --protoset: %v", err)
	}
	if len(b) > maxProtosetBytes {
		return nil, fmt.Errorf("grpc: --protoset is over %d MB", maxProtosetBytes>>20)
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(b, &set); err != nil {
		return nil, fmt.Errorf("grpc: --protoset is not a FileDescriptorSet (make one with protoc --descriptor_set_out=F --include_imports, or buf build -o F): %v", err)
	}
	return filesFrom(set.File)
}

// filesFrom builds a registry, filling well-known imports (google/protobuf/*)
// the set or the server left out from the ones compiled into brench.
func filesFrom(fds []*descriptorpb.FileDescriptorProto) (*protoregistry.Files, error) {
	have := map[string]bool{}
	for _, fd := range fds {
		have[fd.GetName()] = true
	}
	for i := 0; i < len(fds); i++ {
		for _, dep := range fds[i].GetDependency() {
			if have[dep] {
				continue
			}
			d, err := protoregistry.GlobalFiles.FindFileByPath(dep)
			if err != nil {
				return nil, fmt.Errorf("grpc: descriptor %s imports %s, which neither the server nor the protoset provides", fds[i].GetName(), dep)
			}
			have[dep] = true
			fds = append(fds, protodesc.ToFileDescriptorProto(d))
		}
	}
	files, err := protodesc.NewFiles(&descriptorpb.FileDescriptorSet{File: fds})
	if err != nil {
		return nil, fmt.Errorf("grpc: bad descriptors: %v", err)
	}
	return files, nil
}

// reflector asks one reflection service for descriptor files.
type reflector struct {
	ask   func(symbol, file string) ([][]byte, error)
	close func()
}

func reflectV1(ctx context.Context, conn *grpc.ClientConn) (*reflector, error) {
	st, err := reflectionpb.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	if err != nil {
		return nil, err
	}
	return &reflector{close: func() { _ = st.CloseSend() }, ask: func(symbol, file string) ([][]byte, error) {
		req := &reflectionpb.ServerReflectionRequest{MessageRequest: &reflectionpb.ServerReflectionRequest_FileByFilename{FileByFilename: file}}
		if symbol != "" {
			req = &reflectionpb.ServerReflectionRequest{MessageRequest: &reflectionpb.ServerReflectionRequest_FileContainingSymbol{FileContainingSymbol: symbol}}
		}
		// io.EOF: the server already ended the stream (say, Unauthenticated);
		// its status comes from Recv.
		if err := st.Send(req); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		resp, err := st.Recv()
		if err != nil {
			return nil, err
		}
		if e := resp.GetErrorResponse(); e != nil {
			return nil, fmt.Errorf("grpc reflection: %s", e.GetErrorMessage())
		}
		return resp.GetFileDescriptorResponse().GetFileDescriptorProto(), nil
	}}, nil
}

// reflectV1Alpha uses the deprecated v1alpha service on purpose: it is the
// only one older servers offer.
//
//nolint:staticcheck // SA1019: v1alpha is deprecated but still deployed
func reflectV1Alpha(ctx context.Context, conn *grpc.ClientConn) (*reflector, error) {
	st, err := v1alphapb.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	if err != nil {
		return nil, err
	}
	return &reflector{close: func() { _ = st.CloseSend() }, ask: func(symbol, file string) ([][]byte, error) {
		req := &v1alphapb.ServerReflectionRequest{MessageRequest: &v1alphapb.ServerReflectionRequest_FileByFilename{FileByFilename: file}}
		if symbol != "" {
			req = &v1alphapb.ServerReflectionRequest{MessageRequest: &v1alphapb.ServerReflectionRequest_FileContainingSymbol{FileContainingSymbol: symbol}}
		}
		// io.EOF: the server already ended the stream (say, Unauthenticated);
		// its status comes from Recv.
		if err := st.Send(req); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		resp, err := st.Recv()
		if err != nil {
			return nil, err
		}
		if e := resp.GetErrorResponse(); e != nil {
			return nil, fmt.Errorf("grpc reflection: %s", e.GetErrorMessage())
		}
		return resp.GetFileDescriptorResponse().GetFileDescriptorProto(), nil
	}}, nil
}

// reflectFiles asks the server for the file defining svc and every file it
// imports: reflection v1 first, then v1alpha when v1 is unimplemented (older
// grpc-java and grpc-go servers only have v1alpha).
func reflectFiles(ctx context.Context, conn *grpc.ClientConn, svc string, md metadata.MD) (*protoregistry.Files, error) {
	if md != nil {
		ctx = metadata.NewOutgoingContext(ctx, md)
	}
	files, err := reflectWith(ctx, conn, svc, reflectV1)
	if status.Code(err) == codes.Unimplemented {
		files, err = reflectWith(ctx, conn, svc, reflectV1Alpha)
	}
	if err != nil {
		return nil, reflectErr(err)
	}
	return files, nil
}

func reflectWith(ctx context.Context, conn *grpc.ClientConn, svc string, open func(context.Context, *grpc.ClientConn) (*reflector, error)) (*protoregistry.Files, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r, err := open(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer r.close()
	got := map[string]*descriptorpb.FileDescriptorProto{}
	ask := func(symbol, file string) error {
		bs, err := r.ask(symbol, file)
		if err != nil {
			return err
		}
		for _, b := range bs {
			fd := &descriptorpb.FileDescriptorProto{}
			if err := proto.Unmarshal(b, fd); err != nil {
				return fmt.Errorf("grpc reflection: bad descriptor: %v", err)
			}
			got[fd.GetName()] = fd
		}
		return nil
	}
	if err := ask(svc, ""); err != nil {
		return nil, err
	}
	for round := 0; round < 100; round++ {
		var missing []string
		for _, fd := range got {
			for _, dep := range fd.GetDependency() {
				if got[dep] == nil {
					if _, err := protoregistry.GlobalFiles.FindFileByPath(dep); err != nil {
						missing = append(missing, dep)
					}
				}
			}
		}
		if len(missing) == 0 {
			break
		}
		for _, dep := range missing {
			if got[dep] != nil {
				continue
			}
			if err := ask("", dep); err != nil {
				return nil, err
			}
			if got[dep] == nil {
				return nil, fmt.Errorf("grpc reflection: server did not return %s", dep)
			}
		}
	}
	fds := make([]*descriptorpb.FileDescriptorProto, 0, len(got))
	for _, fd := range got {
		fds = append(fds, fd)
	}
	return filesFrom(fds)
}

func reflectErr(err error) error {
	if _, ok := status.FromError(err); !ok {
		return err // already worded ("grpc reflection: ...")
	}
	if status.Code(err) == codes.Unimplemented {
		return errors.New("grpc: the server offers no reflection (neither grpc.reflection.v1 nor v1alpha): pass --proto FILE.proto or --protoset FILE (protoc --descriptor_set_out=FILE --include_imports)")
	}
	if c := status.Code(err); c == codes.Unauthenticated || c == codes.PermissionDenied {
		return fmt.Errorf("grpc: reflection failed: %s: the server lists its methods only with the right metadata (send it as headers, e.g. -H \"authorization: Bearer ...\")", c)
	}
	return fmt.Errorf("grpc: reflection failed: %s", grpcErrText(err))
}

// grpcErrText is a status message without addresses.
func grpcErrText(err error) string {
	st, _ := status.FromError(err)
	if errors.Is(err, errPrivateAddress) || strings.Contains(st.Message(), errPrivateAddress.Error()) {
		return "blocked: private address (" + PrivateHint + ")"
	}
	if st.Code() == codes.Unavailable {
		return "Unavailable: could not connect to the server (is it running, and is --plaintext right for it?)"
	}
	return st.Code().String()
}

func (c *grpcClient) describe() string { return "grpc " + c.kind }

func (c *grpcClient) session(i int) protoSession {
	s := &grpcSession{c: c, conn: c.conns[i%len(c.conns)]}
	c.mu.Lock()
	c.sessions = append(c.sessions, s)
	c.mu.Unlock()
	return s
}

func (c *grpcClient) close() {
	c.mu.Lock()
	for _, s := range c.sessions {
		s.closeStream()
	}
	c.mu.Unlock()
	for _, conn := range c.conns {
		_ = conn.Close()
	}
}

// streamTotals merges every session's stream counters (nil for unary).
func (c *grpcClient) streamTotals() *streamTotals {
	if c.kind == models.GRPCUnary || c.kind == "" {
		return nil
	}
	t := &streamTotals{kind: c.kind}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.sessions {
		s.acc.mu.Lock()
		t.add(&s.acc.streamTotals)
		s.acc.mu.Unlock()
	}
	return t
}

var (
	serverStreamDesc = grpc.StreamDesc{ServerStreams: true}
	clientStreamDesc = grpc.StreamDesc{ClientStreams: true}
	bidiStreamDesc   = grpc.StreamDesc{ServerStreams: true, ClientStreams: true}
)

type grpcSession struct {
	c    *grpcClient
	conn *grpc.ClientConn
	resp []byte

	acc struct {
		mu sync.Mutex // the session's goroutine writes, result snapshots read
		streamTotals
	}

	// bidi: one stream kept across iterations
	mu       sync.Mutex // guards st/cancel against close() at the end
	st       grpc.ClientStream
	cancel   context.CancelFunc
	timer    *time.Timer
	inStream int
}

func (s *grpcSession) close() {}

func (s *grpcSession) do(ctx context.Context, intended time.Time, measured bool) (int, string) {
	switch s.c.kind {
	case models.GRPCServerStream:
		return s.serverStream(ctx, intended, measured)
	case models.GRPCClientStream:
		return s.clientStream(ctx, intended, measured)
	case models.GRPCBidi:
		return s.bidi(ctx, measured)
	}
	ctx, cancel := context.WithTimeout(ctx, s.c.timeout)
	defer cancel()
	if s.c.md != nil {
		ctx = metadata.NewOutgoingContext(ctx, s.c.md)
	}
	if tp, ok := traceparentFrom(ctx); ok {
		ctx = metadata.AppendToOutgoingContext(ctx, "traceparent", tp)
	}
	req := s.c.req
	err := s.conn.Invoke(ctx, s.c.method, &req, &s.resp, grpc.ForceCodecV2(rawCodec{}))
	if err == nil {
		return noStatus, ""
	}
	return noStatus, grpcCategory(err)
}

func (s *grpcSession) newStream(ctx context.Context, desc *grpc.StreamDesc) (grpc.ClientStream, error) {
	if s.c.md != nil {
		ctx = metadata.NewOutgoingContext(ctx, s.c.md)
	}
	if tp, ok := traceparentFrom(ctx); ok {
		ctx = metadata.AppendToOutgoingContext(ctx, "traceparent", tp)
	}
	return s.conn.NewStream(ctx, desc, s.c.method, grpc.ForceCodecV2(rawCodec{}))
}

// sendErr turns a failed SendMsg into the call's real status: io.EOF from
// SendMsg means the server ended the stream, and RecvMsg tells why.
func sendErr(st grpc.ClientStream, err error, resp *[]byte) error {
	if !errors.Is(err, io.EOF) {
		return err
	}
	for {
		rerr := st.RecvMsg(resp)
		if rerr == nil {
			continue
		}
		if errors.Is(rerr, io.EOF) {
			return status.Error(codes.Unknown, "server ended the stream early")
		}
		return rerr
	}
}

// serverStream: one call sends the request and reads the stream to its end
// (or --stream-messages). The sender records the whole call from the
// intended start; first message and gaps go to the stream totals.
func (s *grpcSession) serverStream(ctx context.Context, intended time.Time, measured bool) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, s.c.timeout)
	defer cancel()
	st, err := s.newStream(ctx, &serverStreamDesc)
	if err != nil {
		return noStatus, grpcCategory(err)
	}
	req := s.c.req
	if err := st.SendMsg(&req); err != nil {
		return noStatus, grpcCategory(sendErr(st, err, &s.resp))
	}
	if err := st.CloseSend(); err != nil {
		return noStatus, grpcCategory(err)
	}
	var prev time.Time
	n := 0
	for {
		err := st.RecvMsg(&s.resp)
		now := clock.Now()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if measured {
				s.acc.mu.Lock()
				s.acc.messages += int64(n)
				s.acc.mu.Unlock()
			}
			return noStatus, grpcCategory(err)
		}
		n++
		if measured {
			s.acc.mu.Lock()
			if n == 1 {
				s.acc.first.Record(now.Sub(intended))
			} else {
				s.acc.gap.Record(now.Sub(prev))
			}
			s.acc.mu.Unlock()
		}
		prev = now
		if s.c.streamMsgs > 0 && n >= s.c.streamMsgs {
			break // enough: the deferred cancel ends the stream
		}
	}
	if measured {
		s.acc.mu.Lock()
		s.acc.messages += int64(n)
		s.acc.streams++
		s.acc.mu.Unlock()
	}
	return noStatus, ""
}

// clientStream: one call sends --stream-messages messages, paced from the
// intended start at --stream-rate when set, half-closes and waits for the
// reply.
func (s *grpcSession) clientStream(ctx context.Context, intended time.Time, measured bool) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, s.c.timeout)
	defer cancel()
	st, err := s.newStream(ctx, &clientStreamDesc)
	if err != nil {
		return noStatus, grpcCategory(err)
	}
	req := s.c.req
	for i := 0; i < s.c.streamMsgs; i++ {
		if s.c.streamRate > 0 && i > 0 {
			if !sleepUntil(ctx, intended.Add(time.Duration(i)*time.Second/time.Duration(s.c.streamRate))) {
				return noStatus, grpcCategory(status.FromContextError(ctx.Err()).Err())
			}
		}
		if err := st.SendMsg(&req); err != nil {
			return noStatus, grpcCategory(sendErr(st, err, &s.resp))
		}
	}
	closed := clock.Now()
	if err := st.CloseSend(); err != nil {
		return noStatus, grpcCategory(err)
	}
	if err := st.RecvMsg(&s.resp); err != nil {
		return noStatus, grpcCategory(err)
	}
	if measured {
		now := clock.Now()
		s.acc.mu.Lock()
		s.acc.after.Record(now.Sub(closed))
		s.acc.messages += int64(s.c.streamMsgs)
		s.acc.streams++
		s.acc.mu.Unlock()
	}
	return noStatus, ""
}

// bidi: every iteration is one round trip (send one message, read one
// reply) on a stream the session keeps open, so the executor's schedule
// gives per-message, coordinated-omission-corrected latency. The stream is
// reopened after an error and after --stream-messages round trips.
func (s *grpcSession) bidi(ctx context.Context, measured bool) (int, string) {
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	if st == nil {
		sctx, cancel := context.WithCancel(ctx)
		var err error
		if st, err = s.newStream(sctx, &bidiStreamDesc); err != nil {
			cancel()
			return noStatus, grpcCategory(err)
		}
		s.mu.Lock()
		s.st, s.cancel, s.inStream = st, cancel, 0
		s.timer = time.AfterFunc(s.c.timeout, cancel)
		s.mu.Unlock()
		if measured {
			s.acc.mu.Lock()
			s.acc.streams++
			s.acc.mu.Unlock()
		}
	} else {
		s.timer.Reset(s.c.timeout)
	}
	req := s.c.req
	err := st.SendMsg(&req)
	if err != nil {
		err = sendErr(st, err, &s.resp)
	} else {
		err = st.RecvMsg(&s.resp)
		if errors.Is(err, io.EOF) {
			err = status.Error(codes.Unknown, "server ended the stream early")
		}
	}
	fired := !s.timer.Stop()
	if err != nil {
		s.closeStream()
		if fired && ctx.Err() == nil {
			return noStatus, "grpc " + codes.DeadlineExceeded.String()
		}
		return noStatus, grpcCategory(err)
	}
	if measured {
		s.acc.mu.Lock()
		s.acc.messages++
		s.acc.mu.Unlock()
	}
	s.inStream++
	if s.c.streamMsgs > 0 && s.inStream >= s.c.streamMsgs {
		s.endStream()
	}
	return noStatus, ""
}

// endStream half-closes the bidi stream and waits (bounded) for the server
// to end it, so the server sees a clean end of stream.
func (s *grpcSession) endStream() {
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	if st == nil {
		return
	}
	s.timer.Reset(s.c.timeout)
	if st.CloseSend() == nil {
		for st.RecvMsg(&s.resp) == nil {
		}
	}
	s.closeStream()
}

func (s *grpcSession) closeStream() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.st, s.cancel, s.timer = nil, nil, nil
}

// grpcCategory is the error class of a failed call: "grpc " plus the status
// code name, e.g. "grpc Unavailable", "grpc DeadlineExceeded".
func grpcCategory(err error) string {
	st, ok := status.FromError(err)
	if !ok {
		return categorizeError(err)
	}
	if st.Code() == codes.Unavailable && strings.Contains(st.Message(), errPrivateAddress.Error()) {
		return "blocked: private address"
	}
	return "grpc " + st.Code().String()
}

// rawCodec sends pre-encoded request bytes and discards the reply bytes. It
// keeps the "proto" name, so the content type is application/grpc+proto.
type rawCodec struct{}

func (rawCodec) Marshal(v any) (mem.BufferSlice, error) {
	b, ok := v.(*[]byte)
	if !ok {
		return nil, fmt.Errorf("rawCodec: unexpected %T", v)
	}
	return mem.BufferSlice{mem.SliceBuffer(*b)}, nil
}

func (rawCodec) Unmarshal(_ mem.BufferSlice, _ any) error { return nil }

func (rawCodec) Name() string { return "proto" }
