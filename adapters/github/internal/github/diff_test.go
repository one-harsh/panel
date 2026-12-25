package github

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const filesPath = pullPath + "/files"

func TestDiff_IsTheLinesOfTheHeadEachBlockShows(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, filesPath, 200, `[
		{"filename":"orders.py","patch":"@@ -3,5 +3,7 @@ def total():\n a\n-@@ -1 +1 @@\n+b\n@@ -20 +22 @@\n-c\n+d"},
		{"filename":"gone.py","patch":"@@ -1,2 +0,0 @@\n-a\n-b"},
		{"filename":"logo.png"}
	]`, nil)

	diff, err := f.client.Diff(context.Background(), 42)

	require.NoError(t, err)
	assert.Equal(t, map[string][]Lines{"orders.py": {{Start: 3, End: 9}, {Start: 22, End: 22}}}, diff)
}

func TestDiff_AFailedPageFailsTheRead(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, filesPath, 502, ``, nil)

	_, err := f.client.Diff(context.Background(), 42)

	assert.True(t, surfacev1.Retryable(err))
}
