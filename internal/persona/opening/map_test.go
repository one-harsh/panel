package opening

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

// Adds a file of so many blocks, each one long added line.
func grow(s Survey, path string, blocks, width int) Survey {
	s.Diff.Text += fmt.Sprintf("diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", path, path, path, path)
	for i := range blocks {
		hunk := review.Hunk{Path: path, OldStart: 10 * i, NewStart: 10*i + 1, NewLines: 1}
		s.Diff.Text += fmt.Sprintf("@@ -%d,0 +%d,1 @@ part\n+%s\n", hunk.OldStart, hunk.NewStart, strings.Repeat("x", width))
		s.Diff.Hunks = append(s.Diff.Hunks, hunk)
		s.Hunks = append(s.Hunks, hunk)
	}
	return s
}

func TestPrepareSurvey_AMapGivesEachFileAndBlockInPlaceOfTheDiff(t *testing.T) {
	s := grow(grow(survey(), "data/big.txt", 2, 130<<10), "many.lock", maxMappedBlocks+1, 1)

	_, text := prepareSurvey(t, s)

	assert.Contains(t, text, `<material kind="map">
files: 5, blocks: 56, lines added: 57, lines removed: 1, KiB of diff: 262
[h1] a.py +2 -1, blocks: 1
  [h1] @@ -1,7 +1,8 @@ +2 -1
[h2] b.py (added) +2 -0, blocks: 1
  [h2] @@ -0,0 +1,2 @@ +2 -0
[h3] img.png (binary) +0 -0, blocks: 1
[h5-h6] data/big.txt +2 -0, blocks: 2
  [h5] @@ -0,0 +1,1 @@ part +1 -0
  [h6] @@ -10,0 +11,1 @@ part +1 -0
[h7-h57] many.lock +51 -0, blocks: 51
</material>`)
	assert.NotContains(t, text, `kind="diff"`)
	assert.Contains(t, text, "new_pb2.py: h4 (", "a marked file is listed, never mapped")
	_, again := prepareSurvey(t, s)
	assert.Equal(t, text, again)
}

func TestPrepareSurvey_AMappedBlockReadsAsTheWholeDiffShowsIt(t *testing.T) {
	_, whole := prepareSurvey(t, survey())

	surveyed, _ := prepareSurvey(t, grow(survey(), "data/big.txt", 3, 100<<10))

	blocks := surveyed.Mapped()
	require.Len(t, blocks, len(surveyed.Hunks()), "every number issued can be read")
	assert.Contains(t, whole, blocks[:3].Show())
	assert.Contains(t, blocks[3].Text, "+C = 3", "a marked file's too, for the Scout to decide on it")
}

func TestPrepareSurvey_BlocksNoSpecialistCanBeGivenAreNamed(t *testing.T) {
	surveyed, _ := prepareSurvey(t, grow(survey(), "data/big.txt", 2, tools.MaxPartitionBytes))

	assert.Contains(t, surveyed.Assignment(), "larger than that: h5, h6.")
}

// What is left out counts toward the map's size, as the Scout is given both.
func TestPrepareSurvey_AMapPastItsCapIsNotPlanned(t *testing.T) {
	s := grow(survey(), "data/big.txt", 3, 100<<10)
	for i := range maxMapBytes / 200 {
		s.Excluded = append(s.Excluded, review.Exclusion{Hunk: review.Hunk{Path: fmt.Sprintf("%s%d/a.py", strings.Repeat("d", 200), i)}, Reason: "vendored"})
	}

	surveyed, err := PrepareSurvey(s)

	require.NoError(t, err)
	assert.Equal(t, "the change is too large to plan: its map is 219 KiB, and the most Panel takes is 192 KiB", surveyed.Unplanned())
	s.Excluded = s.Excluded[:1]
	surveyed, _ = prepareSurvey(t, s)
	assert.Empty(t, surveyed.Unplanned())
}
