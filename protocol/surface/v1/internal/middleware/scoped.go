package middleware

import (
	"context"
	"encoding/json"

	"github.com/one-harsh/panel/protocol/jsonrpc"
)

func Scoped(scope jsonrpc.Scope) jsonrpc.Middleware {
	return func(next jsonrpc.Handler) jsonrpc.Handler {
		return func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
			ctx, done := scope(ctx, call)
			result, err := next(ctx, call)
			done(err)
			return result, err
		}
	}
}
