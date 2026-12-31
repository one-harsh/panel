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
		"a version not offered":      {surfacev1.MethodInitialize, initializeParams, `{"version":"2.0","capabilities":{}}`, jsonrpc.CodeInternalError},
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
		"calling: a declared read left out is the adapter failing":       {Calling, `{"reads":{"checks":true}}`, change + `}`, ``},
		"calling: Panel's answers belong to conversation, not to a read": {Calling, `{"conversation":true}`, change + `}`, ``},
		"calling: Panel's answers are dropped without it":                {Calling, `{}`, change + `,"answers":[]}`, change + `}`},
		"calling: an answer that is no object":                           {Calling, `{}`, `"change"`, ``},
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

func TestDeclared_TheRecordGoesOutOnlyWhereDeclared(t *testing.T) {
	publish := strings.TrimSuffix(publishParams(cited, ""), "}") + `,"record":"1.H4sI+/8="}`
	for capabilities, want := range map[string]string{`{"record":true}`: "1.H4sI+/8=", `{"record":false}`: "", `{}`: ""} {
		for _, side := range []Side{Calling, Answering} {
			t.Run(capabilities, func(t *testing.T) {
				sent, _, err := exchange(initialized(t, side, capabilities), surfacev1.MethodPublish, publish, `{"threads":[]}`)

				require.NoError(t, err)
				var published struct{ Record string }
				require.NoError(t, json.Unmarshal(sent, &published))
				assert.Equal(t, want, published.Record)
			})
		}
	}
}

func TestDeclared_ARecordThatCouldEndTheMarkupHidingItIsRefusedOnBothSides(t *testing.T) {
	publish := strings.TrimSuffix(publishParams(cited, ""), "}") + `,"record":"1.a-->b"}`
	for _, side := range []Side{Calling, Answering} {
		_, _, err := exchange(initialized(t, side, `{"record":true}`), surfacev1.MethodPublish, publish, `{"threads":[]}`)

		assert.Equal(t, jsonrpc.CodeInvalidParams, codeOf(t, err))
	}
}

func TestDeclared_TheRecordIsAskedForOnlyWhereDeclared(t *testing.T) {
	for _, side := range []Side{Calling, Answering} {
		_, kept, err := exchange(initialized(t, side, `{"record":true}`), surfacev1.MethodReadRecord, `{}`, `{"record":"1.H4sI+/8="}`)
		require.NoError(t, err)
		assert.JSONEq(t, `{"record":"1.H4sI+/8="}`, string(kept))

		_, none, err := exchange(initialized(t, side, `{"record":true}`), surfacev1.MethodReadRecord, `{}`, `{}`)
		require.NoError(t, err)
		assert.JSONEq(t, `{}`, string(none), "none is a record left out")

		_, _, err = exchange(initialized(t, side, `{}`), surfacev1.MethodReadRecord, `{}`, `{}`)
		assert.Equal(t, jsonrpc.CodeMethodNotFound, codeOf(t, err))
	}
}

func TestDeclared_ARequestIsMarkedOnlyWhereDeclared(t *testing.T) {
	for _, side := range []Side{Calling, Answering} {
		_, _, err := exchange(initialized(t, side, `{"acknowledge":true}`), surfacev1.MethodAcknowledge, `{"request":"4051"}`, `{}`)
		require.NoError(t, err)

		_, _, err = exchange(initialized(t, side, `{}`), surfacev1.MethodAcknowledge, `{"request":"4051"}`, `{}`)
		assert.Equal(t, jsonrpc.CodeMethodNotFound, codeOf(t, err))
	}
}

func TestDeclared_AQuestionIsReadAndAnsweredOnlyWhereDeclared(t *testing.T) {
	const (
		asked  = `{"message":{"id":"IC_1","author":"sam","role":"writer","body":"/panel why?","at":"2026-12-30T09:00:00Z"},"can_write":true,"answered":false}`
		change = `"message":"3312","change":{"repository":"acme/shop","head":"` + head + `","target":"main","merge_base":"` + head + `"}`
	)
	for _, side := range []Side{Calling, Answering} {
		_, _, err := exchange(initialized(t, side, `{"conversation":true}`), surfacev1.MethodReadMessage, `{"message":"3312"}`, asked)
		require.NoError(t, err)
		for answer, accepted := range map[string]bool{
			`{"text":"Yes.","may_change_verdict":false}`:                   true,
			`{"failed":"out of time"}`:                                     true,
			`{"text":"Yes."}`:                                              false,
			`{"text":"Yes.","may_change_verdict":false,"failed":"or not"}`: false,
		} {
			_, _, err = exchange(initialized(t, side, `{"conversation":true}`), surfacev1.MethodAnswer, `{`+change+`,"answer":`+answer+`}`, `{}`)
			assert.Equal(t, accepted, err == nil, answer)
		}

		_, _, err = exchange(initialized(t, side, `{}`), surfacev1.MethodReadMessage, `{"message":"3312"}`, asked)
		assert.Equal(t, jsonrpc.CodeMethodNotFound, codeOf(t, err))
		_, _, err = exchange(initialized(t, side, `{}`), surfacev1.MethodAnswer, `{`+change+`,"answer":{"failed":"out of time"}}`, `{}`)
		assert.Equal(t, jsonrpc.CodeMethodNotFound, codeOf(t, err))
	}
}

func TestDeclared_ThreadsAreReadBackOnlyWhereDeclared(t *testing.T) {
	const declared = `{"previous_review":true,"record":true,"threads":{"lines":true,"replies":true}}`
	for _, side := range []Side{Calling, Answering} {
		_, _, err := exchange(initialized(t, side, declared), surfacev1.MethodReadPrevious, `{}`, `{"threads":[{"thread":"T1","finding":"f1","resolved_by":"person","resolver":"reviewer","replies":[{"by":"author","role":"author","body":"It rounds in a.py."}]}]}`)
		require.NoError(t, err)

		_, _, err = exchange(initialized(t, side, `{}`), surfacev1.MethodReadPrevious, `{}`, `{"threads":[]}`)
		assert.Equal(t, jsonrpc.CodeMethodNotFound, codeOf(t, err))
	}
}
