package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestAcknowledge_ReactsToTheCommentThatAsked(t *testing.T) {
	a, host := initialized(t, github.Access{React: true})
	host.EXPECT().AcknowledgeInvocation(ctx, int64(4051)).Return(nil).Once()

	require.NoError(t, a.Acknowledge(ctx, surfacev1.AcknowledgeParams{Request: "4051"}))

	for _, request := range []string{"", "0", "-1", "../issues/7", "99999999999999999999"} {
		var unknown *surfacev1.NotThisAdapters
		assert.ErrorAs(t, a.Acknowledge(ctx, surfacev1.AcknowledgeParams{Request: request}), &unknown, request)
	}
}
