package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/protocol/jsonrpc"
)

func TestScoped_TheScopeSeesTheCallAndHearsItsOutcome(t *testing.T) {
	var heard error
	scope := func(ctx context.Context, call *jsonrpc.Call) (context.Context, func(error)) {
		return context.WithValue(ctx, call, call.Method), func(err error) { heard = err }
	}

	given := errors.New("refused")
	err := through(context.Background(), func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
		assert.Equal(t, "publish", ctx.Value(call))
		return nil, given
	}, Scoped(scope), Recover(), Timeout(time.Hour))
	assert.Equal(t, given, err)
	assert.Equal(t, given, heard)

	_ = through(context.Background(), panics, Scoped(scope), Recover())
	var panicked *PanicError
	assert.ErrorAs(t, heard, &panicked, "a panic is an outcome the scope hears too")
}
