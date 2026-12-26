package gitlab

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/internal/lines"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func diffOf(t *testing.T) Diff {
	t.Helper()
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(reviewed + "/versions")).RunAndReturn(replying(200, `[{"id":110},{"id":108}]`, nil)).Once()
	rt.EXPECT().RoundTrip(asking(reviewed + "/versions/110")).RunAndReturn(replying(200, `{
		"base_commit_sha":"ba5e","start_commit_sha":"57a7","head_commit_sha":"4ead","diffs":[
		{"old_path":"order.py","new_path":"orders.py","diff":"@@ -3,3 +3,4 @@ def total():\n a\n-@@ -1 +1 @@\n+b\n+c\n d\n@@ -20,2 +21,2 @@\n-e\n+f\n g\n\\ No newline at end of file\n"},
		{"old_path":"gone.py","new_path":"gone.py","diff":"@@ -1,2 +0,0 @@\n-a\n-b\n"},
		{"old_path":"huge.py","new_path":"huge.py","diff":"","too_large":true}]}`, nil)).Once()
	diff, err := client.Diff(context.Background(), "7", 42)
	require.NoError(t, err)
	return diff
}

func TestDiff_IsTheLatestVersionsAndWhatItShowsOfEachFile(t *testing.T) {
	diff := diffOf(t)

	assert.Equal(t, surfacev1.Revision("4ead"), diff.Head)
	assert.Len(t, diff.Files, 3)
	assert.Equal(t, "orders.py", diff.Files["orders.py"].Path)
	assert.Equal(t, []lines.Range{{Start: 3, End: 6}, {Start: 21, End: 22}}, diff.Files["orders.py"].Blocks)
	assert.Empty(t, diff.Files["gone.py"].Blocks)
	assert.Empty(t, diff.Files["huge.py"].Blocks)
}

func TestDiff_NoVersionYetIsAFailureWorthTryingAgain(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(reviewed + "/versions")).RunAndReturn(replying(200, `[]`, nil)).Once()

	_, err := client.Diff(context.Background(), "7", 42)

	assert.True(t, surfacev1.Retryable(err))
}
