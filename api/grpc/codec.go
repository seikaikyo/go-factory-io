package grpcapi

import (
	"encoding/json"

	"google.golang.org/grpc/encoding"
)

// The message types in types.go are plain Go structs, not generated protobuf
// messages, so the default proto codec cannot decode them. The server speaks
// JSON instead: clients send Content-Type application/grpc+json, which a
// grpc-go client selects with grpc.CallContentSubtype("json"). Importing this
// package registers the codec for every gRPC client and server in the
// process, as encoding.RegisterCodec requires registration at init time.
type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error)      { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
func (jsonCodec) Name() string                       { return "json" }

func init() { encoding.RegisterCodec(jsonCodec{}) }
