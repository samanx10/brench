package prototarget

import (
	"context"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/reflection"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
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
//	}
//	message EchoReply { string message = 1; }
//	service Target { rpc Echo(EchoRequest) returns (EchoReply); }
const (
	GRPCService = "brench.target.Target"
	GRPCMethod  = "brench.target.Target/Echo"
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
			}},
			{Name: proto.String("EchoReply"), Field: []*descriptorpb.FieldDescriptorProto{field("message", 1, str)}},
		},
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name: proto.String("Target"),
			Method: []*descriptorpb.MethodDescriptorProto{{
				Name: proto.String("Echo"), InputType: proto.String(".brench.target.EchoRequest"), OutputType: proto.String(".brench.target.EchoReply"),
			}},
		}},
	}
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

// NewGRPCServer returns a server with the Target service and server
// reflection registered. Stalls are aligned to start.
func NewGRPCServer(start time.Time) (*grpc.Server, error) {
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

	handler := func(_ any, ctx context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
		req := dynamicpb.NewMessage(in)
		if err := dec(req); err != nil {
			return nil, err
		}
		every := time.Duration(get(req, "stall_every_s").Int()) * time.Second
		stall := time.Duration(get(req, "stall_for_ms").Int()) * time.Millisecond
		if every > 0 && stall > 0 {
			if phase := time.Since(start) % every; phase < stall {
				if !sleepCtx(ctx, stall-phase) {
					return nil, ctx.Err()
				}
			}
		}
		if d := time.Duration(get(req, "delay_ms").Int()) * time.Millisecond; d > 0 {
			if !sleepCtx(ctx, d) {
				return nil, ctx.Err()
			}
		}
		if c := codes.Code(get(req, "code").Int()); c != codes.OK {
			return nil, status.Error(c, "requested status")
		}
		reply := dynamicpb.NewMessage(out)
		reply.Set(out.Fields().ByName("message"), get(req, "message"))
		return reply, nil
	}
	s := grpc.NewServer()
	s.RegisterService(&grpc.ServiceDesc{
		ServiceName: GRPCService,
		HandlerType: (*any)(nil),
		Methods:     []grpc.MethodDesc{{MethodName: "Echo", Handler: handler}},
		Metadata:    "brench/target.proto",
	}, struct{}{})
	refl := reflection.NewServerV1(reflection.ServerOptions{Services: s, DescriptorResolver: files})
	reflectionpb.RegisterServerReflectionServer(s, refl)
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
