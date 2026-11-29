package grpcapi

import (
	"context"
	"encoding/json"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

// clientJSON is a client-side JSON codec that is not registered, so the call
// below depends only on the codec the server package registers, as a client
// in another language or process would.
type clientJSON struct{}

func (clientJSON) Marshal(v any) ([]byte, error)      { return json.Marshal(v) }
func (clientJSON) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
func (clientJSON) Name() string                       { return "json" }

// TestServerDecodesJSONContentSubtype checks that a server built from this
// package answers application/grpc+json without any codec set up by the
// caller. Before the codec was registered here every unary RPC failed while
// decoding the request.
func TestServerDecodesJSONContentSubtype(t *testing.T) {
	conn := legacy(t, "")
	resp := &GetStatusResponse{}
	err := conn.Invoke(context.Background(), method+"GetStatus", &GetStatusRequest{}, resp,
		grpc.ForceCodec(clientJSON{}))
	if err != nil {
		t.Fatalf("GetStatus over application/grpc+json: %v (code %s)", err, status.Code(err))
	}
	if resp.CommState == "" {
		t.Errorf("GetStatus returned an empty comm_state: %+v", resp)
	}
}
