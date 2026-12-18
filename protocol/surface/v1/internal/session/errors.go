package session

import (
	"errors"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Each error the contract declares says its own wire form, so the answering
// side asks the error and the calling side reads it back through the
// contract's own list; anything else crosses as JSON-RPC's own error.
func ToWire(err error) error {
	var wire surfacev1.WireError
	if errors.As(err, &wire) {
		return &jsonrpc.Error{Code: wire.WireCode(), Message: wire.WireMessage(), Data: wire.WireData()}
	}
	return err
}

func FromWire(err error) error {
	var rpc *jsonrpc.Error
	if errors.As(err, &rpc) {
		if known, ok := surfacev1.FromWire(rpc.Code, rpc.Message, rpc.Data); ok {
			return known
		}
	}
	return err
}
