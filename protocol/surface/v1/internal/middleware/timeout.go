package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/one-harsh/panel/protocol/jsonrpc"
)

type TimeoutError struct {
	Method string
	Limit  time.Duration
	Err    error
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("jsonrpc: %s was not answered within %s", e.Method, e.Limit)
}

func (e *TimeoutError) Unwrap() error { return e.Err }

func Timeout(limit time.Duration) jsonrpc.Middleware {
	return func(next jsonrpc.Handler) jsonrpc.Handler {
		return func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
			bounded, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			result, err := next(bounded, call)
			// Only this layer's own deadline is a timeout: a caller that gave
			// up first sees its own reason.
			if err != nil && ctx.Err() == nil && errors.Is(bounded.Err(), context.DeadlineExceeded) {
				return nil, &TimeoutError{Method: call.Method, Limit: limit, Err: err}
			}
			return result, err
		}
	}
}
