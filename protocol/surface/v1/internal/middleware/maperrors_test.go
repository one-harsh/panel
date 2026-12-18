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

func TestMapErrors_EveryErrorTheContractDeclaresRoundTripsWhole(t *testing.T) {
	for _, sent := range []surfacev1.WireError{
		&surfacev1.CouldNotRead{Message: "m", Retryable: true},
		&surfacev1.NotPermitted{Message: "m"},
		&surfacev1.NoSharedVersion{Message: "m"},
		&surfacev1.NotThisAdapters{Message: "m"},
		&surfacev1.CouldNotPublish{Message: "m", Published: true, Retryable: true},
	} {
		t.Run(sent.Error(), func(t *testing.T) {
			_, wire := call(jsonrpc.Chain(failingWith(sent), MapErrors(Answering)), surfacev1.MethodPublish, `{}`)
			var rpc *jsonrpc.Error
			require.ErrorAs(t, wire, &rpc)

			_, read := call(jsonrpc.Chain(failingWith(rpc), MapErrors(Calling)), surfacev1.MethodPublish, `{}`)

			assert.Equal(t, sent.WireCode(), rpc.Code)
			assert.Equal(t, "m", rpc.Message)
			assert.Equal(t, sent, read, "read back as the error that was sent, its data included")
		})
	}
}

func TestMapErrors_AnythingElsePassesUnchanged(t *testing.T) {
	unknown := &jsonrpc.Error{Code: -1, Message: "m"}
	malformed := &jsonrpc.Error{Code: surfacev1.CodeCouldNotRead, Message: "m", Data: json.RawMessage(`"yes"`)}
	local := errors.New("transport down")

	_, fromUnknown := call(jsonrpc.Chain(failingWith(unknown), MapErrors(Calling)), "x", `{}`)
	_, fromMalformed := call(jsonrpc.Chain(failingWith(malformed), MapErrors(Calling)), "x", `{}`)
	_, fromLocal := call(jsonrpc.Chain(failingWith(local), MapErrors(Answering)), "x", `{}`)
	result, none := call(jsonrpc.Chain(answering(map[string]string{"x": `{}`}, map[string]json.RawMessage{}), MapErrors(Calling)), "x", `{}`)

	assert.Equal(t, unknown, fromUnknown)
	assert.Equal(t, &surfacev1.CouldNotRead{Message: "m"}, fromMalformed, "data malformed reads as false, so no retry is made on a guess")
	assert.Equal(t, local, fromLocal, "left for the server to answer as an internal error")
	assert.NoError(t, none)
	assert.JSONEq(t, `{}`, string(result))
}
