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

func TestPrepareSurvey_TheAssignmentSaysHowToPlanFromTheMap(t *testing.T) {
	surveyed, _ := prepareSurvey(t, grow(survey(), "data/big.txt", 2, tools.MaxPartitionBytes))

	assert.Equal(t, `<assignment role="scout">
This change is too large to read whole, so you are given a map of it in place of its diff: every file and every block, `+
		`with the number, the place and the lines added and removed of each. A file of more than 50 blocks has only its own line. `+
		`Read with read_blocks what you need to see to plan: what the change is made of, and what it decides. `+
		`Place the rest with their file, by path and size, without reading them, and never say of a block you did not read what it holds. `+
		`Blocks may be placed by range, such as h12-h19.
A partition holds at most 256 KiB of diff, all a Specialist is given at once. These are each larger than that: h5, h6. `+
		`Place each alone in a partition of its own; it is listed as not examined.
</assignment>`, surveyed.Assignment())
}

func TestPrepareSurvey_APathReplacedByAnotherKindIsMappedAsDeletedAndAdded(t *testing.T) {
	s := grow(survey(), "data/big.txt", 3, 100<<10)
	gone, came := review.Hunk{Path: "conf", OldStart: 1, OldLines: 1}, review.Hunk{Path: "conf", NewStart: 1, NewLines: 2}
	s.Diff.Text += "diff --git a/conf b/conf\ndeleted file mode 120000\n--- a/conf\n+++ /dev/null\n@@ -1,1 +0,0 @@\n-etc/conf\n" +
		"diff --git a/conf b/conf\nnew file mode 100644\n--- /dev/null\n+++ b/conf\n@@ -0,0 +1,2 @@\n+a\n+b\n"
	s.Diff.Hunks, s.Hunks = append(s.Diff.Hunks, gone, came), append(s.Hunks, gone, came)

	_, text := prepareSurvey(t, s)

	assert.Contains(t, text, "\n[h8] conf (deleted) +0 -1, blocks: 1\n  [h8] @@ -1,1 +0,0 @@ +0 -1\n"+
		"[h9] conf (added) +2 -0, blocks: 1\n  [h9] @@ -0,0 +1,2 @@ +2 -0\n")
}

func TestPrepareSurvey_AMapSaysWhereAFileWasRenamedFrom(t *testing.T) {
	s := grow(survey(), "data/big.txt", 3, 100<<10)
	moved := review.Hunk{Path: "new.py"}
	s.Diff.Text += "diff --git a/old.py b/new.py\nsimilarity index 100%\nrename from old.py\nrename to new.py\n"
	s.Diff.Hunks, s.Hunks = append(s.Diff.Hunks, moved), append(s.Hunks, moved)

	_, text := prepareSurvey(t, s)

	assert.Contains(t, text, "\n[h8] new.py (rename from old.py) +0 -0, blocks: 1\n")
}

// What is left out counts toward the map's size, as the Scout is given both.
func TestPrepareSurvey_AMapPastItsCapWithWhatItLeavesOutIsNotPlanned(t *testing.T) {
	for name, leaveOut := range map[string]func(Survey, string) Survey{
		"excluded": func(s Survey, path string) Survey {
			s.Excluded = append(s.Excluded, review.Exclusion{Hunk: review.Hunk{Path: path}, Reason: "vendored"})
			return s
		},
		"marked": func(s Survey, path string) Survey {
			s = grow(s, path, 1, 1)
			s.MarkedByChange = append(s.MarkedByChange, review.Exclusion{Hunk: s.Hunks[len(s.Hunks)-1], Reason: "generated"})
			return s
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := leaveOut(grow(survey(), "data/big.txt", 3, 100<<10), "one/a.py")
			surveyed, _ := prepareSurvey(t, s)
			assert.Empty(t, surveyed.Unplanned())
			for i := range maxMapBytes / 200 {
				s = leaveOut(s, fmt.Sprintf("%s%d/a.py", strings.Repeat("d", 200), i))
			}

			surveyed, err := PrepareSurvey(s)

			require.NoError(t, err)
			assert.Contains(t, surveyed.Unplanned(), "its map and the list of files left out of it come to ")
		})
	}
}

func TestPrepareSurvey_AMapJustPastItsCapIsSaidToBeLargerThanIt(t *testing.T) {
	s := grow(survey(), "data/big.txt", 3, 100<<10)
	_, text := prepareSurvey(t, s)
	material := text[strings.Index(text, `<material kind="map">`):]
	s.Excluded[0].Reason += strings.Repeat("x", maxMapBytes-len(material)+1)

	surveyed, err := PrepareSurvey(s)

	require.NoError(t, err)
	assert.Contains(t, surveyed.Unplanned(), "come to 193 KiB, and the most Panel takes is 192 KiB")
}

func TestPrepareSurvey_AMapListsFilesLeftOutByDirectoryAndMarkedBlocksByRange(t *testing.T) {
	s := grow(survey(), "data/big.txt", 3, 100<<10)
	for _, path := range []string{"vendor/a.py", "vendor/b.py", "vendor/a.py", "one.py"} {
		s.Excluded = append(s.Excluded, review.Exclusion{Hunk: review.Hunk{Path: path}, Reason: "vendored"})
	}
	s = grow(s, "gen/api.py", 3, 1)
	for _, hunk := range s.Hunks[len(s.Hunks)-3:] {
		s.MarkedByChange = append(s.MarkedByChange, review.Exclusion{Hunk: hunk, Reason: "marked"})
	}

	_, text := prepareSurvey(t, s)

	assert.Contains(t, text, "\nvendor/ (2 files): vendored\none.py: vendored\n</material>")
	assert.Contains(t, text, "\ngen/api.py: h8-h10 (3 lines added, 0 removed): marked")
}

// Every persona is given the plan, and one made from a map can hold thousands
// of hunks.
func TestPrepare_ThePlanOfAMappedChangeIsListedByFile(t *testing.T) {
	r, p := inputs()
	r.Mapped = true
	r.Plan.Partitions[0].Hunks = append(r.Plan.Partitions[0].Hunks, review.Hunk{Path: "main.go", NewStart: 1, NewLines: 1}, review.Hunk{Path: "pricing/pricing.go", NewStart: 40, NewLines: 1})
	r.Plan.Excluded = append(r.Plan.Excluded, review.Exclusion{Hunk: review.Hunk{Path: "pricing/mock_rate.go"}, Reason: "generated"})
	const listed = "p1, examined by correctness, security\n  pricing/pricing.go\n  main.go\n  tests is not examined here: no tests exist for this package\n\n" +
		"Excluded:\n  pricing/ (2 files): generated\n"

	assert.Contains(t, prepare(t, r, p).Opening()[0].Text, listed)

	s := synthesis()
	s.Plan, s.Mapped = r.Plan, true
	synthesized, err := PrepareSynthesis(s)
	require.NoError(t, err)
	assert.Contains(t, synthesized.Opening()[0].Text, listed)
}
