package gitlab

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func diffOf(t *testing.T) Diff {
	t.Helper()
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(reviewed + "/versions")).RunAndReturn(replying(200, `[{"id":110},{"id":108}]`, nil)).Once()
	rt.EXPECT().RoundTrip(asking(reviewed + "/versions/110")).RunAndReturn(replying(200, `{
		"base_commit_sha":"ba5e","start_commit_sha":"57a7","head_commit_sha":"4ead","diffs":[
		{"old_path":"order.py","new_path":"orders.py"},{"old_path":"gone.py","new_path":"gone.py"}]}`, nil)).Once()
	diff, err := client.Diff(context.Background(), "7", 42)
	require.NoError(t, err)
	return diff
}

func TestDiff_IsTheLatestVersionsFilesByTheirPathOnTheHead(t *testing.T) {
	diff := diffOf(t)

	assert.Equal(t, surfacev1.Revision("4ead"), diff.Head)
	require.Len(t, diff.Files, 2)
	assert.Equal(t, "orders.py", diff.Files["orders.py"].Path)
	assert.Equal(t, "gone.py", diff.Files["gone.py"].Path)
}

func TestDiff_NoVersionYetIsAFailureWorthTryingAgain(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(reviewed + "/versions")).RunAndReturn(replying(200, `[]`, nil)).Once()

	_, err := client.Diff(context.Background(), "7", 42)

	assert.True(t, surfacev1.Retryable(err))
}
