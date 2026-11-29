package grpcapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"testing"

	"github.com/dashfactory/go-factory-io/pkg/driver/gem"
	"github.com/dashfactory/go-factory-io/pkg/transport/hsms"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// jsonCodec matches the hand-written message types in types.go, which are
// plain structs rather than generated protobuf messages.
type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error)      { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
func (jsonCodec) Name() string                       { return "json" }

func init() { encoding.RegisterCodec(jsonCodec{}) }

const (
	readTok  = "read-token-aaaa"
	writeTok = "write-token-bbbb"
	method   = "/secsgem.v1.SECSGEMService/"
)

// dial serves s over an in-memory listener with the same server options
// Serve uses, and returns a client connection to it.
func dial(t *testing.T, s *Server) *grpc.ClientConn {
	t.Helper()
	ln := bufconn.Listen(1 << 20)
	gs := grpc.NewServer(s.serverOptions()...)
	RegisterSECSGEMServiceServer(gs, s)
	go gs.Serve(ln)
	t.Cleanup(gs.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return ln.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.CallContentSubtype("json")),
	)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// fixture returns an unconnected session and a handler with one EC and the
// START command.
func fixture() (*hsms.Session, *gem.Handler) {
	session := hsms.NewSession(hsms.DefaultConfig("127.0.0.1:0", hsms.RolePassive, 1), slog.Default())
	handler := gem.NewHandler(session, 1, "TEST-EQ", "1.0.0", slog.Default())
	handler.Variables().DefineEC(&gem.EquipmentConstant{
		ECID: 1, Name: "Temperature", Value: float64(350.0), MinValue: float64(0), MaxValue: float64(500), Units: "C",
	})
	handler.Commands().Register("START", func(ctx context.Context, params []gem.CommandParam) gem.CommandStatus {
		return gem.CommandOK
	})
	return session, handler
}

func withAuth(t *testing.T, a Auth) *grpc.ClientConn {
	session, handler := fixture()
	return dial(t, NewServerWithAuth(session, handler, nil, a))
}

func legacy(t *testing.T, token string) *grpc.ClientConn {
	session, handler := fixture()
	return dial(t, NewServer(session, handler, nil, token))
}

func call(conn *grpc.ClientConn, rpc, token string) codes.Code {
	ctx := context.Background()
	if token != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	}
	var err error
	switch rpc {
	case "GetStatus":
		err = conn.Invoke(ctx, method+rpc, &GetStatusRequest{}, &GetStatusResponse{})
	case "SetEquipmentConstant":
		resp := &SetECResponse{}
		err = conn.Invoke(ctx, method+rpc, &SetECRequest{Ecid: 1, Value: "360"}, resp)
		if err == nil && !resp.Success {
			return codes.Unknown
		}
	case "ExecuteCommand":
		resp := &ExecuteCommandResponse{}
		err = conn.Invoke(ctx, method+rpc, &ExecuteCommandRequest{Command: "START"}, resp)
		if err == nil && resp.Code != int32(gem.CommandOK) {
			return codes.Unknown
		}
	}
	return status.Code(err)
}

// TestAuthScopeSeparation checks that the read token cannot reach the RPCs
// that change equipment state, that a deployment without a write token closes
// them, and that the read RPCs accept either token.
func TestAuthScopeSeparation(t *testing.T) {
	both := withAuth(t, Auth{ReadToken: readTok, WriteToken: writeTok})
	readOnly := withAuth(t, Auth{ReadToken: readTok})
	none := withAuth(t, Auth{})

	tests := []struct {
		name  string
		conn  *grpc.ClientConn
		rpc   string
		token string
		want  codes.Code
	}{
		{"read RPC with read token", both, "GetStatus", readTok, codes.OK},
		{"read RPC with write token", both, "GetStatus", writeTok, codes.OK},
		{"read RPC without token", both, "GetStatus", "", codes.Unauthenticated},
		{"read RPC with wrong token", both, "GetStatus", "nope", codes.Unauthenticated},
		{"SetEC with read token", both, "SetEquipmentConstant", readTok, codes.PermissionDenied},
		{"ExecuteCommand with read token", both, "ExecuteCommand", readTok, codes.PermissionDenied},
		{"SetEC with write token", both, "SetEquipmentConstant", writeTok, codes.OK},
		{"ExecuteCommand with write token", both, "ExecuteCommand", writeTok, codes.OK},

		{"read-only: read RPC", readOnly, "GetStatus", readTok, codes.OK},
		{"read-only: SetEC closed", readOnly, "SetEquipmentConstant", readTok, codes.PermissionDenied},
		{"read-only: ExecuteCommand closed", readOnly, "ExecuteCommand", readTok, codes.PermissionDenied},

		{"no tokens: read RPC open", none, "GetStatus", "", codes.OK},
		{"no tokens: SetEC closed", none, "SetEquipmentConstant", "", codes.PermissionDenied},
		{"no tokens: ExecuteCommand closed", none, "ExecuteCommand", "", codes.PermissionDenied},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := call(tc.conn, tc.rpc, tc.token); got != tc.want {
				t.Errorf("%s: code %s, want %s", tc.rpc, got, tc.want)
			}
		})
	}
}

// TestNewServerKeepsSingleToken pins the behavior of the original
// constructor: one token grants every RPC, and no token leaves all open.
func TestNewServerKeepsSingleToken(t *testing.T) {
	open := legacy(t, "")
	single := legacy(t, readTok)

	for _, rpc := range []string{"GetStatus", "SetEquipmentConstant", "ExecuteCommand"} {
		if got := call(open, rpc, ""); got != codes.OK {
			t.Errorf("NewServer(\"\") %s: code %s, want OK", rpc, got)
		}
		if got := call(single, rpc, readTok); got != codes.OK {
			t.Errorf("NewServer(token) %s: code %s, want OK", rpc, got)
		}
	}
	if got := call(single, "SetEquipmentConstant", ""); got != codes.Unauthenticated {
		t.Errorf("NewServer(token) SetEC without token: code %s, want Unauthenticated", got)
	}
}
