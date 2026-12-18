package middleware

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Each error the contract declares says its own wire form, so the answering
// side asks the error and the calling side reads it back through the
// contract's own list; anything else crosses as JSON-RPC's own error.
func MapErrors(at Side) jsonrpc.Middleware {
	return func(next jsonrpc.Handler) jsonrpc.Handler {
		return func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
			result, err := next(ctx, call)
			var wire surfacev1.WireError
			var rpc *jsonrpc.Error
			switch {
			case err == nil:
				return result, nil
			case at == Answering && errors.As(err, &wire):
				return nil, &jsonrpc.Error{Code: wire.WireCode(), Message: wire.WireMessage(), Data: wire.WireData()}
			case at == Calling && errors.As(err, &rpc):
				if known, ok := surfacev1.FromWire(rpc.Code, rpc.Message, rpc.Data); ok {
					return nil, known
				}
			}
			return nil, err
		}
	}
}
