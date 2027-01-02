package github

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAcknowledgeInvocation_GoesToTheComment(t *testing.T) {
	f := opened(t)
	sent := asks(t, f, `{"id":9}`)

	require.NoError(t, f.client.AcknowledgeInvocation(context.Background(), 4051))

	assert.Equal(t, []map[string]any{{"path": "/repos/acme/shop/issues/comments/4051/reactions", "content": "eyes"}}, *sent)
}

func TestAcknowledgeInvocation_FindsACommentOnTheCode(t *testing.T) {
	f := opened(t)
	f.on(http.MethodPost, "/repos/acme/shop/issues/comments/4051/reactions", 404, `{}`, nil)
	f.on(http.MethodPost, "/repos/acme/shop/pulls/comments/4051/reactions", 201, `{"id":9}`, nil)

	require.NoError(t, f.client.AcknowledgeInvocation(context.Background(), 4051))
}
