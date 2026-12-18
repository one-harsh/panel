package middleware

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	head             = "9f2c0000000000000000000000000000000000aa"
	initializeParams = `{"versions":["1.0"],"repository":"acme/shop","change":"42"}`
)

var aChange = `{"repository":"acme/shop","head":"` + head + `","target":"main","merge_base":"` + head + `"}`

func publishParams(evidence, extra string) string {
	finding := `{"id":"f1","lens":"correctness","severity":"blocking","anchor":{"kind":"change"},"substance":{"problem":"p","impact":"i","remedy":"r"}` + evidence + `}`
	review := `{"verdict":{"outcome":"blocked","holds":["blocked"]},"summary":"s","risks":[],"shortfalls":[]` + extra + `,"findings":[` + finding +
		`],"excluded":[],"rules_not_applied":[],"usage":[]}`
	return `{"key":"k","change":` + aChange + `,"review":` + review + `,"actions":{"request_changes":"set","approve":true,"check":"failure"}}`
}

const cited = `,"citations":[{"path":"a.py","start_line":1,"end_line":1}],"agrees_with":["c1"]`

// The handler below a layer answers each method with a raw result and keeps
// what each call carried down to it.
func answering(answers map[string]string, sent map[string]json.RawMessage) jsonrpc.Handler {
	return func(_ context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
		sent[call.Method] = call.Params
		return json.RawMessage(answers[call.Method]), nil
	}
}

func failingWith(err error) jsonrpc.Handler {
	return func(context.Context, *jsonrpc.Call) (json.RawMessage, error) { return nil, err }
}

func call(handler jsonrpc.Handler, method, params string) (json.RawMessage, error) {
	return handler(context.Background(), &jsonrpc.Call{ID: json.RawMessage("1"), Method: method, Params: json.RawMessage(params)})
}

func codeOf(t *testing.T, err error) int {
	t.Helper()
	var rpc *jsonrpc.Error
	require.ErrorAs(t, err, &rpc)
	return rpc.Code
}

func initialized(t *testing.T, at Side, capabilities string, more map[string]string, sent map[string]json.RawMessage) jsonrpc.Handler {
	t.Helper()
	answers := map[string]string{surfacev1.MethodInitialize: `{"version":"1.0","capabilities":` + capabilities + `}`}
	for method, result := range more {
		answers[method] = result
	}
	handler := jsonrpc.Chain(answering(answers, sent), Enforce(at))
	_, err := call(handler, surfacev1.MethodInitialize, initializeParams)
	require.NoError(t, err)
	return handler
}

func waits(ctx context.Context, _ *jsonrpc.Call) (json.RawMessage, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func panics(context.Context, *jsonrpc.Call) (json.RawMessage, error) { panic("layer bug") }

func through(ctx context.Context, handler jsonrpc.Handler, layers ...jsonrpc.Middleware) error {
	_, err := jsonrpc.Chain(handler, layers...)(ctx, &jsonrpc.Call{Method: "publish"})
	return err
}
