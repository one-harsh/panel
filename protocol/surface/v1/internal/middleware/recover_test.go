package middleware

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRecover_APanicIsTheCallsError(t *testing.T) {
	assert.EqualError(t, through(context.Background(), panics, Recover()), "jsonrpc: publish panicked: layer bug")
}
