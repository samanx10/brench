package loadtest

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/metadata"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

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
	req     []byte
	md      metadata.MD
	timeout time.Duration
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
	dial := protoDialer(e.limits, dials)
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
	c := &grpcClient{method: "/" + svc + "/" + meth, timeout: time.Duration(cfg.TimeoutSeconds) * time.Second}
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
	if g.Protoset != "" {
		files, err = loadProtoset(g.Protoset)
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
	if md.IsStreamingClient() || md.IsStreamingServer() {
		return nil, fmt.Errorf("grpc: %s/%s is a streaming method; brench sends unary calls only", svc, meth)
	}
	return md, nil
}

// maxProtosetBytes bounds a protoset file.
const maxProtosetBytes = 16 << 20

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

// reflectFiles asks the server (reflection v1) for the file defining svc
// and every file it imports.
func reflectFiles(ctx context.Context, conn *grpc.ClientConn, svc string, md metadata.MD) (*protoregistry.Files, error) {
	if md != nil {
		ctx = metadata.NewOutgoingContext(ctx, md)
	}
	stream, err := reflectionpb.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	if err != nil {
		return nil, reflectErr(err)
	}
	defer func() { _ = stream.CloseSend() }()
	got := map[string]*descriptorpb.FileDescriptorProto{}
	ask := func(req *reflectionpb.ServerReflectionRequest) error {
		if err := stream.Send(req); err != nil {
			return reflectErr(err)
		}
		resp, err := stream.Recv()
		if err != nil {
			return reflectErr(err)
		}
		if e := resp.GetErrorResponse(); e != nil {
			return fmt.Errorf("grpc reflection: %s", e.GetErrorMessage())
		}
		for _, b := range resp.GetFileDescriptorResponse().GetFileDescriptorProto() {
			fd := &descriptorpb.FileDescriptorProto{}
			if err := proto.Unmarshal(b, fd); err != nil {
				return fmt.Errorf("grpc reflection: bad descriptor: %v", err)
			}
			got[fd.GetName()] = fd
		}
		return nil
	}
	if err := ask(&reflectionpb.ServerReflectionRequest{MessageRequest: &reflectionpb.ServerReflectionRequest_FileContainingSymbol{FileContainingSymbol: svc}}); err != nil {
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
			if err := ask(&reflectionpb.ServerReflectionRequest{MessageRequest: &reflectionpb.ServerReflectionRequest_FileByFilename{FileByFilename: dep}}); err != nil {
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
	if status.Code(err) == codes.Unimplemented {
		return errors.New("grpc: the server does not offer reflection (grpc.reflection.v1): pass --protoset FILE (protoc --descriptor_set_out=FILE --include_imports)")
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

func (c *grpcClient) describe() string { return "grpc unary" }

func (c *grpcClient) session(i int) protoSession {
	return &grpcSession{c: c, conn: c.conns[i%len(c.conns)]}
}

func (c *grpcClient) close() {
	for _, conn := range c.conns {
		_ = conn.Close()
	}
}

type grpcSession struct {
	c    *grpcClient
	conn *grpc.ClientConn
	resp []byte
}

func (s *grpcSession) close() {}

func (s *grpcSession) do(ctx context.Context) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, s.c.timeout)
	defer cancel()
	if s.c.md != nil {
		ctx = metadata.NewOutgoingContext(ctx, s.c.md)
	}
	req := s.c.req
	err := s.conn.Invoke(ctx, s.c.method, &req, &s.resp, grpc.ForceCodecV2(rawCodec{}))
	if err == nil {
		return noStatus, ""
	}
	return noStatus, grpcCategory(err)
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
