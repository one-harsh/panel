package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestDeclared_TheHandshakeComesFirstAtAVersionOffered(t *testing.T) {
	for name, tc := range map[string]struct {
		method, params, answer string
		code                   int
	}{
		"anything before initialize": {surfacev1.MethodReadChange, `{}`, ``, jsonrpc.CodeInvalidRequest},
		"a version not offered":      {surfacev1.MethodInitialize, initializeParams, `{"version":"1.1","capabilities":{}}`, jsonrpc.CodeInternalError},
		"an answer it cannot read":   {surfacev1.MethodInitialize, initializeParams, `[]`, jsonrpc.CodeInternalError},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := exchange(newSession(t, Calling), tc.method, tc.params, tc.answer)

			assert.Equal(t, tc.code, codeOf(t, err))
		})
	}
}

func TestDeclared_AnUndeclaredActionOrFieldNeverGoesOut(t *testing.T) {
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
		for _, side := range []Side{Calling, Answering} {
			t.Run(name, func(t *testing.T) {
				s := initialized(t, side, tc.capabilities)

				sent, _, err := exchange(s, surfacev1.MethodPublish, publishParams(cited, ""), `{"threads":[]}`)

				require.NoError(t, err)
				var published struct {
					Actions json.RawMessage
					Review  struct{ Findings []map[string]any }
				}
				require.NoError(t, json.Unmarshal(sent, &published))
				assert.JSONEq(t, tc.actions, string(published.Actions))
				_, agrees := published.Review.Findings[0]["agrees_with"]
				assert.Equal(t, tc.agrees, agrees, "agrees_with rests on the discussion having been read")
			})
		}
	}
}

func TestDeclared_PublishParametersItCannotReadNeverGoOut(t *testing.T) {
	s := initialized(t, Calling, `{}`)

	sent, _, err := exchange(s, surfacev1.MethodPublish, `[]`, ``)

	assert.Equal(t, jsonrpc.CodeInvalidParams, codeOf(t, err))
	assert.Nil(t, sent)
}

func TestDeclared_AReadIsPresentExactlyWhenDeclared(t *testing.T) {
	change := `{"change":` + aChange + `,"description":"d"`
	for name, tc := range map[string]struct {
		side                 Side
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
			s := initialized(t, tc.side, tc.capabilities)

			_, result, err := exchange(s, surfacev1.MethodReadChange, `{}`, tc.answer)

			if tc.want == "" {
				assert.Equal(t, jsonrpc.CodeInternalError, codeOf(t, err))
				return
			}
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(result))
		})
	}
}

func TestDeclared_AClosedFindingGoesOutOnlyAtTheVersionThatHasIt(t *testing.T) {
	closed := `,"closed":[{"id":"f0","anchor":{"kind":"change"},"problem":"p","cause":"fixed","at":"` + head + `"}]`
	for version, want := range map[surfacev1.Version]bool{surfacev1.Version1: false, surfacev1.Version1_1: true} {
		for _, side := range []Side{Calling, Answering} {
			t.Run(string(version), func(t *testing.T) {
				s := newSession(t, side)
				_, _, err := exchange(s, surfacev1.MethodInitialize, `{"versions":["1.0","1.1"],"repository":"acme/shop","change":"42"}`,
					`{"version":"`+string(version)+`","capabilities":{}}`)
				require.NoError(t, err)

				sent, _, err := exchange(s, surfacev1.MethodPublish, publishParams(cited, closed), `{"threads":[]}`)

				require.NoError(t, err)
				var published struct{ Review map[string]json.RawMessage }
				require.NoError(t, json.Unmarshal(sent, &published))
				_, present := published.Review["closed"]
				assert.Equal(t, want, present)
			})
		}
	}
}

func TestDeclared_TheRecordGoesOutOnlyWhereDeclaredAtTheVersionThatHasIt(t *testing.T) {
	publish := strings.TrimSuffix(publishParams(cited, ""), "}") + `,"record":"1.H4sI+/8="}`
	for _, tc := range []struct {
		version      surfacev1.Version
		capabilities string
		want         string
	}{
		{surfacev1.Version1_2, `{"record":true}`, "1.H4sI+/8="},
		{surfacev1.Version1_2, `{"record":false}`, ""},
		{surfacev1.Version1_2, `{}`, ""},
		{surfacev1.Version1_1, `{"record":true}`, ""},
	} {
		for _, side := range []Side{Calling, Answering} {
			t.Run(string(tc.version)+tc.capabilities, func(t *testing.T) {
				s := newSession(t, side)
				_, _, err := exchange(s, surfacev1.MethodInitialize, `{"versions":["1.0","1.1","1.2"],"repository":"acme/shop","change":"42"}`,
					`{"version":"`+string(tc.version)+`","capabilities":`+tc.capabilities+`}`)
				require.NoError(t, err)

				sent, _, err := exchange(s, surfacev1.MethodPublish, publish, `{"threads":[]}`)

				require.NoError(t, err)
				var published struct{ Record string }
				require.NoError(t, json.Unmarshal(sent, &published))
				assert.Equal(t, tc.want, published.Record)
			})
		}
	}
}

func TestDeclared_ARecordThatCouldEndTheMarkupHidingItNeverGoesOut(t *testing.T) {
	publish := strings.TrimSuffix(publishParams(cited, ""), "}") + `,"record":"1.a-->b"}`

	_, _, err := exchange(initialized(t, Calling, `{"record":true}`), surfacev1.MethodPublish, publish, `{"threads":[]}`)

	assert.Equal(t, jsonrpc.CodeInvalidParams, codeOf(t, err))
}
