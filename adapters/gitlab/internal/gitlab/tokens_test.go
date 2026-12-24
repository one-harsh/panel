package gitlab

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScopes_AreTheTokensOwn(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(instance + "/api/v4/personal_access_tokens/self")).
		RunAndReturn(replying(200, `{"id":4,"name":"panel","scopes":["read_api","read_user"]}`, nil)).Once()

	scopes, err := client.Scopes(context.Background())

	require.NoError(t, err)
	assert.Equal(t, []string{"read_api", "read_user"}, scopes)
}
