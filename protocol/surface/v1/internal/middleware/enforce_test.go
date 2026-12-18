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

func TestEnforce_TheHandshakeComesFirstAtAVersionOffered(t *testing.T) {
	failure := errors.New("down")
	for name, tc := range map[string]struct {
		method, params string
		below          jsonrpc.Handler
		code           int
	}{
		"anything before initialize": {surfacev1.MethodReadChange, `{}`, failingWith(failure), jsonrpc.CodeInvalidRequest},
		"a version not offered": {surfacev1.MethodInitialize, initializeParams,
			answering(map[string]string{surfacev1.MethodInitialize: `{"version":"1.1","capabilities":{}}`}, map[string]json.RawMessage{}), jsonrpc.CodeInternalError},
		"an answer it cannot read": {surfacev1.MethodInitialize, initializeParams,
			answering(map[string]string{surfacev1.MethodInitialize: `[]`}, map[string]json.RawMessage{}), jsonrpc.CodeInternalError},
		"a failure below": {surfacev1.MethodInitialize, initializeParams, failingWith(failure), 0},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := call(jsonrpc.Chain(tc.below, Enforce(Calling)), tc.method, tc.params)

			if tc.code == 0 {
				assert.Equal(t, failure, err)
				return
			}
			assert.Equal(t, tc.code, codeOf(t, err))
		})
	}
}

func TestEnforce_AnUndeclaredActionOrFieldNeverGoesOut(t *testing.T) {
	for name, tc := range map[string]struct {
		capabilities string
		actions      string
		agrees       bool
	}{
		"nothing declared": {`{}`, `{"request_changes":"leave","approve":false,"check":"none"}`, false},
		"only the check":   {`{"actions":{"check":true}}`, `{"request_changes":"leave","approve":false,"check":"failure"}`, false},
		"every action and the discussion read": {`{"reads":{"discussion":true},"actions":{"approve":true,"request_changes":true,"check":true}}`,
			`{"request_changes":"set","approve":true,"check":"failure"}`, true},
	} {
		// Both sides hold a publish to what was declared, so an adapter is
		// safe from a caller that is not Panel.
		for _, at := range []Side{Calling, Answering} {
			t.Run(name, func(t *testing.T) {
				sent := map[string]json.RawMessage{}
				handler := initialized(t, at, tc.capabilities, map[string]string{surfacev1.MethodPublish: `{"threads":[]}`}, sent)

				_, err := call(handler, surfacev1.MethodPublish, publishParams(cited, ""))

				require.NoError(t, err)
				var published struct {
					Actions json.RawMessage
					Review  struct{ Findings []map[string]any }
				}
				require.NoError(t, json.Unmarshal(sent[surfacev1.MethodPublish], &published))
				assert.JSONEq(t, tc.actions, string(published.Actions))
				_, agrees := published.Review.Findings[0]["agrees_with"]
				assert.Equal(t, tc.agrees, agrees, "agrees_with rests on the discussion having been read")
			})
		}
	}
}

func TestEnforce_PublishParametersItCannotReadNeverGoOut(t *testing.T) {
	sent := map[string]json.RawMessage{}
	handler := initialized(t, Calling, `{}`, nil, sent)

	_, err := call(handler, surfacev1.MethodPublish, `[]`)

	assert.Equal(t, jsonrpc.CodeInvalidParams, codeOf(t, err))
	assert.NotContains(t, sent, surfacev1.MethodPublish)
}

func TestEnforce_AReadIsPresentExactlyWhenDeclared(t *testing.T) {
	change := `{"change":` + aChange + `,"description":"d"`
	for name, tc := range map[string]struct {
		at                   Side
		capabilities, answer string
		want                 string
	}{
		"calling: what was not declared is dropped, malformed or not": {Calling, `{"reads":{"issues":true}}`,
			change + `,"issues":[],"discussion":[{"malformed":true}],"checks":"not a list"}`, change + `,"issues":[]}`},
		"calling: a declared read left out is the adapter failing": {Calling, `{"reads":{"checks":true}}`, change + `}`, ``},
		"calling: an answer that is no object":                     {Calling, `{}`, `"change"`, ``},
		"answering: a declared read with nothing in it is sent empty": {Answering, `{"reads":{"issues":true,"checks":true}}`,
			change + `,"discussion":[]}`, change + `,"issues":[],"checks":[]}`},
	} {
		t.Run(name, func(t *testing.T) {
			handler := initialized(t, tc.at, tc.capabilities, map[string]string{surfacev1.MethodReadChange: tc.answer}, map[string]json.RawMessage{})

			result, err := call(handler, surfacev1.MethodReadChange, `{}`)

			if tc.want == "" {
				assert.Equal(t, jsonrpc.CodeInternalError, codeOf(t, err))
				return
			}
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(result))
		})
	}
}
