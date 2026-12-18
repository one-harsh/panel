package session

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestErrors_EveryErrorTheContractDeclaresRoundTripsWhole(t *testing.T) {
	for _, sent := range []surfacev1.WireError{
		&surfacev1.CouldNotRead{Message: "m", Retryable: true},
		&surfacev1.NotPermitted{Message: "m"},
		&surfacev1.NoSharedVersion{Message: "m"},
		&surfacev1.NotThisAdapters{Message: "m"},
		&surfacev1.CouldNotPublish{Message: "m", Published: true, Retryable: true},
	} {
		t.Run(sent.Error(), func(t *testing.T) {
			var rpc *jsonrpc.Error
			require.ErrorAs(t, ToWire(sent), &rpc)

			read := FromWire(rpc)

			assert.Equal(t, sent.WireCode(), rpc.Code)
			assert.Equal(t, "m", rpc.Message)
			assert.Equal(t, sent, read, "read back as the error that was sent, its data included")
		})
	}
}

func TestErrors_AnythingElsePassesUnchanged(t *testing.T) {
	unknown := &jsonrpc.Error{Code: -1, Message: "m"}
	malformed := &jsonrpc.Error{Code: surfacev1.CodeCouldNotRead, Message: "m", Data: json.RawMessage(`"yes"`)}
	local := errors.New("transport down")

	assert.Equal(t, unknown, FromWire(unknown))
	assert.Equal(t, &surfacev1.CouldNotRead{Message: "m"}, FromWire(malformed), "data malformed reads as false, so no retry is made on a guess")
	assert.Equal(t, local, ToWire(local), "left for the server to answer as an internal error")
}
