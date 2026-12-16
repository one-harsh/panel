package opening

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

const twoBlocks = `diff --git a/c.py b/c.py
index 1111111..2222222 100644
--- a/c.py
+++ b/c.py
@@ -1,3 +1,3 @@
 a
-b
+B
 c
@@ -20,3 +20,3 @@
 x
-y
+Y
 z
diff --git a/img.png b/img.png
Binary files a/img.png and b/img.png differ
diff --git a/d.py b/d.py
new file mode 100644
--- /dev/null
+++ b/d.py
@@ -0,0 +1 @@
+print(1)
`

var (
	firstBlock  = review.Hunk{Path: "c.py", OldStart: 1, OldLines: 3, NewStart: 1, NewLines: 3}
	secondBlock = review.Hunk{Path: "c.py", OldStart: 20, OldLines: 3, NewStart: 20, NewLines: 3}
	addedD      = review.Hunk{Path: "d.py", NewStart: 1, NewLines: 1}
)

func twoBlocksPatch() repository.Patch {
	return repository.Patch{
		Text:  twoBlocks,
		Old:   []review.CodeRef{{Path: "c.py", StartLine: 1, EndLine: 3}, {Path: "c.py", StartLine: 20, EndLine: 22}},
		New:   []review.CodeRef{{Path: "c.py", StartLine: 1, EndLine: 3}, {Path: "c.py", StartLine: 20, EndLine: 22}, {Path: "d.py", StartLine: 1, EndLine: 1}},
		Hunks: []review.Hunk{firstBlock, secondBlock, {Path: "img.png"}, addedD},
	}
}

func TestPartitionDiff_KeepsOnlyThePartitionsBlocksUnderTheirFilesHeader(t *testing.T) {
	kept, err := PartitionDiff(twoBlocksPatch(), []review.Hunk{
		{Path: "c.py", OldStart: 21, OldLines: 1, NewStart: 21, NewLines: 1},
		addedD,
	})

	require.NoError(t, err)
	assert.Equal(t, `diff --git a/c.py b/c.py
index 1111111..2222222 100644
--- a/c.py
+++ b/c.py
@@ -20,3 +20,3 @@
 x
-y
+Y
 z
diff --git a/d.py b/d.py
new file mode 100644
--- /dev/null
+++ b/d.py
@@ -0,0 +1 @@
+print(1)
`, kept.Text)
	assert.Equal(t, []review.Hunk{secondBlock, addedD}, kept.Hunks)
	assert.Equal(t, []review.CodeRef{{Path: "c.py", StartLine: 20, EndLine: 22}}, kept.Old)
	assert.Equal(t, []review.CodeRef{{Path: "c.py", StartLine: 20, EndLine: 22}, {Path: "d.py", StartLine: 1, EndLine: 1}}, kept.New)
}

func TestPartitionDiff_KeepsAFileThatChangedWithoutAChangedLine(t *testing.T) {
	kept, err := PartitionDiff(twoBlocksPatch(), []review.Hunk{{Path: "img.png"}, {Path: "c.py", OldStart: 2, OldLines: 1, NewStart: 2, NewLines: 1}})

	require.NoError(t, err)
	assert.Equal(t, `diff --git a/c.py b/c.py
index 1111111..2222222 100644
--- a/c.py
+++ b/c.py
@@ -1,3 +1,3 @@
 a
-b
+B
 c
diff --git a/img.png b/img.png
Binary files a/img.png and b/img.png differ
`, kept.Text)
	assert.Equal(t, []review.Hunk{firstBlock, {Path: "img.png"}}, kept.Hunks)
	assert.Equal(t, []review.CodeRef{{Path: "c.py", StartLine: 1, EndLine: 3}}, kept.Old)
}

func TestPartitionDiff_KeepsAFileOnlyRenamed(t *testing.T) {
	text := "diff --git a/auth/old.py b/new.py\nsimilarity index 100%\nrename from auth/old.py\nrename to new.py\n"
	moved := review.Hunk{Path: "new.py", OldPath: "auth/old.py"}

	kept, err := PartitionDiff(repository.Patch{Text: text, Hunks: []review.Hunk{moved}}, []review.Hunk{moved})

	require.NoError(t, err)
	assert.Equal(t, text, kept.Text)
	assert.Equal(t, []review.Hunk{moved}, kept.Hunks)
}

func TestPartitionDiff_RefusesAHunkTheDiffDoesNotShow(t *testing.T) {
	_, err := PartitionDiff(twoBlocksPatch(), []review.Hunk{{Path: "e.py", NewStart: 1, NewLines: 1}})

	assert.ErrorContains(t, err, "opening: the diff shows no block holding e.py")
}
