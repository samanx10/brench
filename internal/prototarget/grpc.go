package prototarget

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	v1alphapb "google.golang.org/grpc/reflection/grpc_reflection_v1alpha"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

// The gRPC test service, built from a descriptor in code so the kit needs no
// protoc step:
//
//	package brench.target;
//	message EchoRequest {
//	  string message = 1;
//	  int32 delay_ms = 2;      // sleep this long before replying
//	  int32 code = 3;          // reply with this gRPC status code (0 = OK)
//	  int32 stall_every_s = 4; // with stall_for_ms: for stall_for_ms of every
//	  int32 stall_for_ms = 5;  // stall_every_s seconds, hold replies
//	  int32 count = 6;         // Stream: how many messages to send
//	  int32 interval_ms = 7;   // Stream: pause between messages
//	}
//	message EchoReply { string message = 1; }
//	service Target {
//	  rpc Echo(EchoRequest) returns (EchoReply);
//	  // delay_ms before the first message, then count messages interval_ms apart.
//	  rpc Stream(EchoRequest) returns (stream EchoReply);
//	  // reads every message; after the half-close waits the last delay_ms and
//	  // replies with the message count.
//	  rpc Collect(stream EchoRequest) returns (EchoReply);
//	  // replies to every message after its delay_ms (and stall).
//	  rpc Chat(stream EchoRequest) returns (stream EchoReply);
//	}
//
// Stalls apply before every reply or streamed message.
const (
	GRPCService       = "brench.target.Target"
	GRPCMethod        = "brench.target.Target/Echo"
	GRPCStreamMethod  = "brench.target.Target/Stream"
	GRPCCollectMethod = "brench.target.Target/Collect"
	GRPCChatMethod    = "brench.target.Target/Chat"
)

// GRPCFile is the descriptor of the test service, for tests that need a
// protoset instead of reflection.
func GRPCFile() *descriptorpb.FileDescriptorProto {
	str := descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()
	i32 := descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum()
	opt := descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum()
	field := func(name string, n int32, t *descriptorpb.FieldDescriptorProto_Type) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{Name: proto.String(name), Number: proto.Int32(n), Type: t, Label: opt, JsonName: proto.String(jsonName(name))}
	}
	return &descriptorpb.FileDescriptorProto{
		Name:    proto.String("brench/target.proto"),
		Package: proto.String("brench.target"),
		Syntax:  proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: proto.String("EchoRequest"), Field: []*descriptorpb.FieldDescriptorProto{
				field("message", 1, str), field("delay_ms", 2, i32), field("code", 3, i32),
				field("stall_every_s", 4, i32), field("stall_for_ms", 5, i32),
				field("count", 6, i32), field("interval_ms", 7, i32),
			}},
			{Name: proto.String("EchoReply"), Field: []*descriptorpb.FieldDescriptorProto{field("message", 1, str)}},
		},
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name: proto.String("Target"),
			Method: []*descriptorpb.MethodDescriptorProto{
				method("Echo", false, false), method("Stream", false, true),
				method("Collect", true, false), method("Chat", true, true),
			},
		}},
	}
}

func method(name string, client, server bool) *descriptorpb.MethodDescriptorProto {
	m := &descriptorpb.MethodDescriptorProto{
		Name: proto.String(name), InputType: proto.String(".brench.target.EchoRequest"), OutputType: proto.String(".brench.target.EchoReply"),
	}
	if client {
		m.ClientStreaming = proto.Bool(true)
	}
	if server {
		m.ServerStreaming = proto.Bool(true)
	}
	return m
}

func jsonName(s string) string {
	out := make([]byte, 0, len(s))
	up := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' {
			up = true
			continue
		}
		if up && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		up = false
		out = append(out, c)
	}
	return string(out)
}

// ServerOptions picks which reflection services NewGRPCServerWith registers.
type ServerOptions struct {
	NoReflectionV1      bool // only v1alpha (older servers)
	NoReflectionV1Alpha bool
	// ReflectionToken, when set, makes server reflection require the
	// metadata "authorization: Bearer <token>" (like servers that list
	// their methods only to authenticated clients); calls stay open.
	ReflectionToken string
}

// NewGRPCServer returns a server with the Target service and server
// reflection (v1 and v1alpha) registered. Stalls are aligned to start.
func NewGRPCServer(start time.Time) (*grpc.Server, error) {
	return NewGRPCServerWith(start, ServerOptions{})
}

// NewGRPCServerWith is NewGRPCServer with a choice of reflection services.
func NewGRPCServerWith(start time.Time, o ServerOptions) (*grpc.Server, error) {
	fd, err := protodesc.NewFile(GRPCFile(), protoregistry.GlobalFiles)
	if err != nil {
		return nil, err
	}
	files := new(protoregistry.Files)
	if err := files.RegisterFile(fd); err != nil {
		return nil, err
	}
	svc := fd.Services().ByName("Target")
	in := svc.Methods().ByName("Echo").Input()
	out := svc.Methods().ByName("Echo").Output()
	fields := in.Fields()
	get := func(m protoreflect.Message, name protoreflect.Name) protoreflect.Value {
		return m.Get(fields.ByName(name))
	}
	// wait holds a reply for the stall (if one is on) and then delay.
	wait := func(ctx context.Context, req protoreflect.Message, delay time.Duration) bool {
		every := time.Duration(get(req, "stall_every_s").Int()) * time.Second
		stall := time.Duration(get(req, "stall_for_ms").Int()) * time.Millisecond
		if every > 0 && stall > 0 {
			if phase := time.Since(start) % every; phase < stall {
				if !sleepCtx(ctx, stall-phase) {
					return false
				}
			}
		}
		return delay <= 0 || sleepCtx(ctx, delay)
	}
	delayOf := func(req protoreflect.Message, name protoreflect.Name) time.Duration {
		return time.Duration(get(req, name).Int()) * time.Millisecond
	}
	reply := func(msg protoreflect.Value) *dynamicpb.Message {
		r := dynamicpb.NewMessage(out)
		r.Set(out.Fields().ByName("message"), msg)
		return r
	}

	handler := func(_ any, ctx context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
		req := dynamicpb.NewMessage(in)
		if err := dec(req); err != nil {
			return nil, err
		}
		if !wait(ctx, req, delayOf(req, "delay_ms")) {
			return nil, ctx.Err()
		}
		if c := codes.Code(get(req, "code").Int()); c != codes.OK {
			return nil, status.Error(c, "requested status")
		}
		return reply(get(req, "message")), nil
	}
	streamH := func(_ any, ss grpc.ServerStream) error {
		ctx := ss.Context()
		req := dynamicpb.NewMessage(in)
		if err := ss.RecvMsg(req); err != nil {
			return err
		}
		if c := codes.Code(get(req, "code").Int()); c != codes.OK {
			return status.Error(c, "requested status")
		}
		n := int(get(req, "count").Int())
		for i := 0; i < n; i++ {
			d := delayOf(req, "interval_ms")
			if i == 0 {
				d = delayOf(req, "delay_ms")
			}
			if !wait(ctx, req, d) {
				return ctx.Err()
			}
			if err := ss.SendMsg(reply(get(req, "message"))); err != nil {
				return err
			}
		}
		return nil
	}
	collectH := func(_ any, ss grpc.ServerStream) error {
		ctx := ss.Context()
		var last *dynamicpb.Message
		n := 0
		for {
			req := dynamicpb.NewMessage(in)
			err := ss.RecvMsg(req)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			last = req
			n++
		}
		if last != nil {
			if !wait(ctx, last, delayOf(last, "delay_ms")) {
				return ctx.Err()
			}
			if c := codes.Code(get(last, "code").Int()); c != codes.OK {
				return status.Error(c, "requested status")
			}
		}
		return ss.SendMsg(reply(protoreflect.ValueOfString(strconv.Itoa(n))))
	}
	chatH := func(_ any, ss grpc.ServerStream) error {
		ctx := ss.Context()
		for {
			req := dynamicpb.NewMessage(in)
			err := ss.RecvMsg(req)
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if !wait(ctx, req, delayOf(req, "delay_ms")) {
				return ctx.Err()
			}
			if c := codes.Code(get(req, "code").Int()); c != codes.OK {
				return status.Error(c, "requested status")
			}
			if err := ss.SendMsg(reply(get(req, "message"))); err != nil {
				return err
			}
		}
	}
	var sopts []grpc.ServerOption
	if o.ReflectionToken != "" {
		want := "Bearer " + o.ReflectionToken
		sopts = append(sopts, grpc.StreamInterceptor(func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, h grpc.StreamHandler) error {
			if strings.HasPrefix(info.FullMethod, "/grpc.reflection.") {
				md, _ := metadata.FromIncomingContext(ss.Context())
				if got := md.Get("authorization"); len(got) != 1 || got[0] != want {
					return status.Error(codes.Unauthenticated, "reflection needs authorization metadata")
				}
			}
			return h(srv, ss)
		}))
	}
	s := grpc.NewServer(sopts...)
	s.RegisterService(&grpc.ServiceDesc{
		ServiceName: GRPCService,
		HandlerType: (*any)(nil),
		Methods:     []grpc.MethodDesc{{MethodName: "Echo", Handler: handler}},
		Streams: []grpc.StreamDesc{
			{StreamName: "Stream", Handler: streamH, ServerStreams: true},
			{StreamName: "Collect", Handler: collectH, ClientStreams: true},
			{StreamName: "Chat", Handler: chatH, ServerStreams: true, ClientStreams: true},
		},
		Metadata: "brench/target.proto",
	}, struct{}{})
	ro := reflection.ServerOptions{Services: s, DescriptorResolver: files}
	if !o.NoReflectionV1 {
		reflectionpb.RegisterServerReflectionServer(s, reflection.NewServerV1(ro))
	}
	if !o.NoReflectionV1Alpha {
		v1alphapb.RegisterServerReflectionServer(s, reflection.NewServer(ro))
	}
	return s, nil
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
