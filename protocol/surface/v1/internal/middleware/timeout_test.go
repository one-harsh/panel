package middleware

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTimeout_OnlyItsOwnDeadlineIsATimeout(t *testing.T) {
	err := through(context.Background(), waits, Timeout(5*time.Millisecond))
	var timeout *TimeoutError
	assert.ErrorAs(t, err, &timeout)
	assert.EqualError(t, err, "jsonrpc: publish was not answered within 5ms")
	assert.ErrorIs(t, err, context.DeadlineExceeded)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	err = through(cancelled, waits, Timeout(time.Hour))
	assert.ErrorIs(t, err, context.Canceled, "a caller that gave up first sees its own reason")
	assert.NotErrorAs(t, err, &timeout)
}
