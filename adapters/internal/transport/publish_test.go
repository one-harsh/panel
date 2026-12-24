package transport

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestNotPublished_SaysWhyAndWhetherTryingAgainMayHelp(t *testing.T) {
	refused := &surfacev1.NotPermitted{Message: "403"}
	assert.Same(t, refused, NotPublished(fmt.Errorf("posting: %w", refused)))
	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "down", Retryable: true}, NotPublished(&surfacev1.CouldNotRead{Message: "down", Retryable: true}))
	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "broken"}, NotPublished(errors.New("broken")))
}
