package middleware

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/one-harsh/panel/protocol/jsonrpc"
)

type PanicError struct {
	Method string
	Value  any
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("jsonrpc: %s panicked: %v", e.Method, e.Value)
}

// On the answering side a panic is an internal error rather than a crash; on
// the calling side, the call failing.
func Recover() jsonrpc.Middleware {
	return func(next jsonrpc.Handler) jsonrpc.Handler {
		return func(ctx context.Context, call *jsonrpc.Call) (result json.RawMessage, err error) {
			defer func() {
				if value := recover(); value != nil {
					result, err = nil, &PanicError{Method: call.Method, Value: value}
				}
			}()
			return next(ctx, call)
		}
	}
}
