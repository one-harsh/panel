package session

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	head             = "9f2c0000000000000000000000000000000000aa"
	initializeParams = `{"versions":["1.0-draft"],"repository":"acme/shop","change":"42"}`
)

var aChange = `{"repository":"acme/shop","head":"` + head + `","target":"main","merge_base":"` + head + `"}`

func publishParams(evidence, extra string) string {
	finding := `{"id":"f1","lens":"correctness","severity":"blocking","anchor":{"kind":"change"},"substance":{"problem":"p","impact":"i","remedy":"r"}` + evidence + `}`
	review := `{"verdict":{"outcome":"blocked","holds":["blocked"]},"summary":"s","risks":[],"shortfalls":[]` + extra + `,"findings":[` + finding +
		`],"excluded":[],"rules_not_applied":[],"usage":[]}`
	return `{"key":"k","change":` + aChange + `,"review":` + review + `,"actions":{"request_changes":"set","approve":true,"check":"failure"}}`
}

const cited = `,"citations":[{"path":"a.py","start_line":1,"end_line":1}],"agrees_with":["c1"]`

func newSession(t *testing.T, side Side) *Session {
	t.Helper()
	s, err := New(side)
	require.NoError(t, err)
	return s
}

// One call through the session: its parameters as they go out and its result
// as it comes back, or the error that stopped it.
func exchange(s *Session, method, params, answer string) (sent, result json.RawMessage, err error) {
	sent, err = s.Params(method, json.RawMessage(params))
	if err != nil {
		return nil, nil, err
	}
	result, err = s.Result(method, sent, json.RawMessage(answer))
	return sent, result, err
}

func codeOf(t *testing.T, err error) int {
	t.Helper()
	var rpc *jsonrpc.Error
	require.ErrorAs(t, err, &rpc)
	return rpc.Code
}

func initialized(t *testing.T, side Side, capabilities string) *Session {
	t.Helper()
	s := newSession(t, side)
	_, _, err := exchange(s, surfacev1.MethodInitialize, initializeParams, `{"version":"1.0-draft","capabilities":`+capabilities+`}`)
	require.NoError(t, err)
	return s
}
