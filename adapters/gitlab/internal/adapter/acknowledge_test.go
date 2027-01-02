package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestAcknowledge_ReactsToTheMergeRequestOrToACommentOnIt(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().ReactWithEyes(ctx, "7", 42, panel).Return(nil).Once()

	require.NoError(t, a.Acknowledge(ctx, surfacev1.AcknowledgeParams{Request: "42"}))

	host.EXPECT().ReactToCommentWithEyes(ctx, "7", 42, int64(42), panel).Return(nil).Once()
	require.NoError(t, a.Acknowledge(ctx, surfacev1.AcknowledgeParams{Request: "note_42"}), "a comment can have the merge request's number")

	for _, request := range []string{"", "43", "!42", "../issues/7", "note_", "note_0", "note_7/../8"} {
		var unknown *surfacev1.NotThisAdapters
		assert.ErrorAs(t, a.Acknowledge(ctx, surfacev1.AcknowledgeParams{Request: request}), &unknown, request)
	}
}
