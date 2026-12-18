package middleware

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestValidate_EveryMessageAgainstTheContract(t *testing.T) {
	validate, err := Validate()
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		method, params, result string
		code                   int
		sent                   bool
	}{
		"the guide's initialize": {surfacev1.MethodInitialize, initializeParams,
			`{"version":"1.0","capabilities":{"reads":{"issues":true},"threads":{"lines":true,"replies":true,"resolving":true},"actions":{"check":true}}}`, 0, true},
		"a finding resting on a citation alone": {surfacev1.MethodPublish, publishParams(`,"citations":[{"path":"a.py","start_line":1,"end_line":1}]`, ""), `{"threads":[]}`, 0, true},
		"a finding resting on a quote alone":    {surfacev1.MethodPublish, publishParams(`,"quotes":[{"source":"description","text":"x"}]`, ""), `{"threads":[]}`, 0, true},
		"a finding resting on nothing":          {surfacev1.MethodPublish, publishParams(``, ""), ``, jsonrpc.CodeInvalidParams, false},
		"a shortfall in no partition":           {surfacev1.MethodPublish, publishParams(cited, `,"shortfalls":[{"reason":"r"}]`), ``, jsonrpc.CodeInvalidParams, false},
		"no versions offered":                   {surfacev1.MethodInitialize, `{"versions":[],"repository":"a","change":"1"}`, ``, jsonrpc.CodeInvalidParams, false},
		"a method still drafted in the guide":   {"read_previous", `{}`, ``, jsonrpc.CodeMethodNotFound, false},
		"an incoherent declaration": {surfacev1.MethodInitialize, initializeParams, `{"version":"1.0","capabilities":{"threads":{"replies":true}}}`,
			jsonrpc.CodeInternalError, true},
		"previous_review with no replies": {surfacev1.MethodInitialize, initializeParams, `{"version":"1.0","capabilities":{"previous_review":true,"threads":{"lines":true}}}`,
			jsonrpc.CodeInternalError, true},
		"standing with nothing to show": {surfacev1.MethodStillStands, `{"change":` + aChange + `}`, `{"stands":true}`, jsonrpc.CodeInternalError, true},
		"a comment at no time": {surfacev1.MethodReadChange, `{}`,
			`{"change":` + aChange + `,"description":"","discussion":[{"id":"1","author":"a","role":"author","body":"b","at":"yesterday"}]}`, jsonrpc.CodeInternalError, true},
	} {
		t.Run(name, func(t *testing.T) {
			sent := map[string]json.RawMessage{}

			_, err := call(jsonrpc.Chain(answering(map[string]string{tc.method: tc.result}, sent), validate), tc.method, tc.params)

			if tc.code == 0 {
				assert.NoError(t, err)
			} else {
				assert.Equal(t, tc.code, codeOf(t, err), "parameters refused are the caller's; a result refused, the adapter failing")
			}
			_, went := sent[tc.method]
			assert.Equal(t, tc.sent, went)
		})
	}
}

func TestValidate_AnErrorFromBelowPassesUnchanged(t *testing.T) {
	validate, err := Validate()
	require.NoError(t, err)
	failure := errors.New("down")

	_, got := call(jsonrpc.Chain(failingWith(failure), validate), surfacev1.MethodReadChange, `{}`)

	assert.Equal(t, failure, got)
}
