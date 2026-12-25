package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestValidate_EveryMessageAgainstTheContract(t *testing.T) {
	s := newSession(t, Calling)
	for name, tc := range map[string]struct {
		method, params, result string
		code                   int
		sent                   bool
	}{
		"the guide's initialize": {surfacev1.MethodInitialize, initializeParams,
			`{"version":"1.0-draft","capabilities":{"reads":{"issues":true},"threads":{"lines":true,"replies":true,"resolving":true},"actions":{"check":true}}}`, 0, true},
		"a finding resting on a citation alone": {surfacev1.MethodPublish, publishParams(`,"citations":[{"path":"a.py","start_line":1,"end_line":1}]`, ""), `{"threads":[]}`, 0, true},
		"a finding resting on a quote alone":    {surfacev1.MethodPublish, publishParams(`,"quotes":[{"source":"description","text":"x"}]`, ""), `{"threads":[]}`, 0, true},
		"a finding resting on nothing":          {surfacev1.MethodPublish, publishParams(``, ""), ``, jsonrpc.CodeInvalidParams, false},
		"a shortfall in no partition":           {surfacev1.MethodPublish, publishParams(cited, `,"shortfalls":[{"reason":"r"}]`), ``, jsonrpc.CodeInvalidParams, false},
		"no versions offered":                   {surfacev1.MethodInitialize, `{"versions":[],"repository":"a","change":"1"}`, ``, jsonrpc.CodeInvalidParams, false},
		"an outcome the contract does not list": {surfacev1.MethodPublish,
			strings.Replace(publishParams(cited, ""), `"outcome":"blocked"`, `"outcome":"maybe"`, 1), ``, jsonrpc.CodeInvalidParams, false},
		"a held outcome the contract does not list": {surfacev1.MethodPublish,
			strings.Replace(publishParams(cited, ""), `"holds":["blocked"]`, `"holds":["blocked","maybe"]`, 1), ``, jsonrpc.CodeInvalidParams, false},
		"a severity the contract does not list": {surfacev1.MethodPublish,
			strings.Replace(publishParams(cited, ""), `"severity":"blocking"`, `"severity":"urgent"`, 1), ``, jsonrpc.CodeInvalidParams, false},
		"lines with no place": {surfacev1.MethodPublish,
			strings.Replace(publishParams(cited, ""), `"anchor":{"kind":"change"}`, `"anchor":{"kind":"lines"}`, 1), ``, jsonrpc.CodeInvalidParams, false},
		"a method still drafted in the guide": {"read_message", `{}`, ``, jsonrpc.CodeMethodNotFound, false},
		"a review started at no time":         {surfacev1.MethodPublish, publishParams(cited, `,"started_at":"yesterday"`), ``, jsonrpc.CodeInvalidParams, false},
		"a review with its start and end": {surfacev1.MethodPublish, publishParams(cited, `,"started_at":"2026-12-10T12:00:00Z","finished_at":"2026-12-10T12:00:28Z"`),
			`{"threads":[]}`, 0, true},
		"an incoherent declaration": {surfacev1.MethodInitialize, initializeParams, `{"version":"1.0-draft","capabilities":{"threads":{"replies":true}}}`,
			jsonrpc.CodeInternalError, true},
		"previous_review with no replies": {surfacev1.MethodInitialize, initializeParams, `{"version":"1.0-draft","capabilities":{"previous_review":true,"record":true,"threads":{"lines":true}}}`,
			jsonrpc.CodeInternalError, true},
		"previous_review with no record": {surfacev1.MethodInitialize, initializeParams, `{"version":"1.0-draft","capabilities":{"previous_review":true,"threads":{"lines":true,"replies":true}}}`,
			jsonrpc.CodeInternalError, true},
		"standing with nothing to show": {surfacev1.MethodStillStands, `{"change":` + aChange + `}`, `{"stands":true}`, jsonrpc.CodeInternalError, true},
		"a comment at no time": {surfacev1.MethodReadChange, `{}`,
			`{"change":` + aChange + `,"description":"","discussion":[{"id":"1","author":"a","role":"author","body":"b","at":"yesterday"}]}`, jsonrpc.CodeInternalError, true},
	} {
		t.Run(name, func(t *testing.T) {
			err := s.validParams(tc.method, json.RawMessage(tc.params))
			sent := err == nil
			if sent {
				err = s.validResult(tc.method, json.RawMessage(tc.result))
			}

			if tc.code == 0 {
				assert.NoError(t, err)
			} else {
				assert.Equal(t, tc.code, codeOf(t, err), "parameters refused are the caller's; a result refused, the adapter failing")
			}
			assert.Equal(t, tc.sent, sent)
		})
	}
}
