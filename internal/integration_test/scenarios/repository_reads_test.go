package scenarios

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

const mainGo = "package main\n\nfunc main() {\n\tprintln(\"one\")\n}\n"

func changeUnderReview(t *testing.T) (*integration_test.Repository, review.Revision) {
	t.Helper()
	fixture := integration_test.NewRepository(t)
	fixture.Write("main.go", mainGo)
	fixture.Write("old.go", "package main\n")
	fixture.Write("before.go", "package main\n\nvar renamed = true\n")
	fixture.Write("logo.bin", "\x00\x01\x02")
	fixture.Write("docs/guide.md", "# Guide\n")
	fixture.Write("near.txt", "a\nb\nc\nd\ne\n")
	forkedAt := fixture.Commit("base")

	fixture.Git("checkout", "--quiet", "-b", "change")
	fixture.Write("main.go", "package main\n\nfunc main() {\n\tprintln(\"two\")\n}\n")
	fixture.Git("rm", "--quiet", "old.go")
	fixture.Git("mv", "before.go", "after.go")
	fixture.Write("logo.bin", "\x00\x03\x04")
	fixture.Write("my notes.txt", "a note\n")
	fixture.Write("café.txt", "un café\n")
	fixture.Write("odd\nname.txt", "needle\n")
	fixture.Write("near.txt", "A\nb\nc\nD\ne\n")
	fixture.Commit("the change")

	fixture.Git("checkout", "--quiet", "main")
	fixture.Write("unrelated.go", "package main\n")
	fixture.Commit("the target moves on")

	return fixture, review.Revision(forkedAt)
}

func TestRepositoryReads_AChangeIsItsHeadAgainstTheMergeBase(t *testing.T) {
	fixture, forkedAt := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()

	head, err := reader.Resolve(ctx, "change")
	require.NoError(t, err)
	target, err := reader.Resolve(ctx, "main")
	require.NoError(t, err)

	mergeBase, err := reader.MergeBase(ctx, head, target)
	require.NoError(t, err)
	assert.Equal(t, forkedAt, mergeBase)
	assert.NotEqual(t, target, mergeBase)

	hunks, err := reader.Hunks(ctx, mergeBase, head)
	require.NoError(t, err)
	assert.ElementsMatch(t, []review.Hunk{
		{Path: "main.go", OldStart: 4, OldLines: 1, NewStart: 4, NewLines: 1},
		{Path: "old.go", OldStart: 1, OldLines: 1},
		{Path: "after.go", OldPath: "before.go"},
		{Path: "logo.bin"},
		{Path: "my notes.txt", NewStart: 1, NewLines: 1},
		{Path: "café.txt", NewStart: 1, NewLines: 1},
		{Path: "odd\nname.txt", NewStart: 1, NewLines: 1},
		{Path: "near.txt", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1},
		{Path: "near.txt", OldStart: 4, OldLines: 1, NewStart: 4, NewLines: 1},
	}, hunks)

	patch, err := reader.Diff(ctx, mergeBase, head, []string{"main.go"}, repository.DiffContext{Lines: 1})
	require.NoError(t, err)
	assert.Contains(t, patch.Text, "+++ b/main.go")
	assert.NotContains(t, patch.Text, "old.go")
	assert.Equal(t, []review.CodeRef{{Path: "main.go", StartLine: 3, EndLine: 5}}, patch.Old)
	assert.Equal(t, []review.CodeRef{{Path: "main.go", StartLine: 3, EndLine: 5}}, patch.New)

	renamed, err := reader.Diff(ctx, mergeBase, head, []string{"before.go", "after.go"}, repository.DiffContext{Lines: 3})
	require.NoError(t, err)
	assert.Contains(t, renamed.Text, "rename to after.go")
}

func TestRepositoryReads_FilesAreReadAtARevisionNotFromTheWorkingDirectory(t *testing.T) {
	fixture, forkedAt := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()
	head, err := reader.Resolve(ctx, "change")
	require.NoError(t, err)

	atHead, err := reader.File(ctx, head, "main.go")
	require.NoError(t, err)
	assert.Contains(t, string(atHead), `println("two")`)

	atBase, err := reader.File(ctx, forkedAt, "main.go")
	require.NoError(t, err)
	assert.Equal(t, mainGo, string(atBase))

	_, err = reader.File(ctx, head, "old.go")
	assert.ErrorIs(t, err, repository.ErrNotFound)

	for _, directory := range []string{"docs", "docs/"} {
		_, err = reader.File(ctx, head, directory)
		assert.ErrorIs(t, err, repository.ErrNotAFile, directory)
	}

	_, err = reader.File(ctx, head, "../outside.txt")
	assert.Error(t, err)
}

func TestRepositoryReads_ListingAndSearching(t *testing.T) {
	fixture, _ := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()
	head, err := reader.Resolve(ctx, "change")
	require.NoError(t, err)

	root, err := reader.List(ctx, head, "")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"after.go", "café.txt", "docs/", "logo.bin", "main.go", "my notes.txt", "near.txt", "odd\nname.txt"}, root)

	docs, err := reader.List(ctx, head, "docs")
	require.NoError(t, err)
	assert.Equal(t, []string{"docs/guide.md"}, docs)

	_, err = reader.List(ctx, head, "nowhere")
	assert.ErrorIs(t, err, repository.ErrNotFound)

	files, err := reader.Files(ctx, head)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"after.go", "café.txt", "docs/guide.md", "logo.bin", "main.go", "my notes.txt", "near.txt", "odd\nname.txt"}, files)

	matches, err := reader.Search(ctx, head, `println\("two"\)`)
	require.NoError(t, err)
	assert.Equal(t, []repository.Match{{Path: "main.go", Line: 4, Text: "\tprintln(\"two\")"}}, matches)

	needles, err := reader.Search(ctx, head, "^needle$")
	require.NoError(t, err)
	assert.Equal(t, []repository.Match{{Path: "odd\nname.txt", Line: 1, Text: "needle"}}, needles)

	none, err := reader.Search(ctx, head, "no such text anywhere")
	require.NoError(t, err)
	assert.Empty(t, none)

	_, err = reader.Search(ctx, head, "(")
	assert.Error(t, err)
}

func TestRepositoryReads_ADiffCanShowTheWholeFunctionAChangeIsIn(t *testing.T) {
	fixture := integration_test.NewRepository(t)
	body := func(changed string) string {
		return "package a\n\nfunc A() {\n\tone()\n\ttwo()\n\t" + changed + "()\n\tfour()\n\tfive()\n}\n\nfunc B() {\n\tsix()\n}\n"
	}
	fixture.Write("a.go", body("three"))
	base := review.Revision(fixture.Commit("base"))
	fixture.Write("a.go", body("tres"))
	head := review.Revision(fixture.Commit("change"))
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())

	patch, err := reader.Diff(t.Context(), base, head, nil, repository.DiffContext{WholeFunction: true})

	require.NoError(t, err)
	assert.Equal(t, []review.CodeRef{{Path: "a.go", StartLine: 3, EndLine: 9}}, patch.New)
	assert.NotContains(t, patch.Text, "six()")
}

func TestRepositoryReads_AFilesHistoryIsReadAtARevision(t *testing.T) {
	fixture, forkedAt := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()
	head, err := reader.Resolve(ctx, "change")
	require.NoError(t, err)

	history, err := reader.History(ctx, head, "main.go", 10)
	require.NoError(t, err)
	require.Len(t, history, 2)
	assert.Equal(t, head, history[0].Revision)
	assert.Equal(t, "the change", history[0].Subject)
	assert.Equal(t, forkedAt, history[1].Revision)

	limited, err := reader.History(ctx, head, "main.go", 1)
	require.NoError(t, err)
	assert.Len(t, limited, 1)

	atBase, err := reader.History(ctx, forkedAt, "main.go", 10)
	require.NoError(t, err)
	assert.Len(t, atBase, 1, "what came after the revision is not its history")

	untouched, err := reader.History(ctx, head, "nowhere.go", 10)
	require.NoError(t, err)
	assert.Empty(t, untouched)
}

func TestRepositoryReads_BlamePutsEachLineToTheCommitThatLastChangedIt(t *testing.T) {
	fixture, forkedAt := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()
	head, err := reader.Resolve(ctx, "change")
	require.NoError(t, err)

	lines, err := reader.Blame(ctx, head, "main.go", 3, 5)
	require.NoError(t, err)
	require.Len(t, lines, 3)
	assert.Equal(t, forkedAt, lines[0].Commit.Revision)
	assert.Equal(t, "base", lines[0].Commit.Subject)
	assert.Equal(t, "func main() {", lines[0].Text)
	assert.Equal(t, head, lines[1].Commit.Revision)
	assert.Equal(t, 4, lines[1].Number)
	assert.Equal(t, "\tprintln(\"two\")", lines[1].Text)
	assert.NotEmpty(t, lines[1].Commit.Author)
	assert.Regexp(t, `^\d{4}-\d{2}-\d{2}T`, lines[1].Commit.Date)

	atBase, err := reader.Blame(ctx, forkedAt, "main.go", 4, 4)
	require.NoError(t, err)
	assert.Equal(t, "\tprintln(\"one\")", atBase[0].Text)

	_, err = reader.Blame(ctx, head, "main.go", 40, 41)
	assert.Error(t, err, "git refuses lines past the end")
}

func TestRepositoryReads_ACommitIsShownWithItsMessageAndWhatItChanged(t *testing.T) {
	fixture, forkedAt := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()
	head, err := reader.Resolve(ctx, "change")
	require.NoError(t, err)
	target, err := reader.Resolve(ctx, "main")
	require.NoError(t, err)

	shown, err := reader.Show(ctx, head, []string{"main.go"}, repository.DiffContext{Lines: 3})
	require.NoError(t, err)
	assert.Equal(t, head, shown.Commit.Revision)
	assert.Equal(t, "the change", shown.Message)
	assert.Equal(t, []review.Revision{forkedAt}, shown.Parents)
	assert.Contains(t, shown.Patch.Text, "+\tprintln(\"two\")")
	assert.NotContains(t, shown.Patch.Text, "old.go")

	root, err := reader.Show(ctx, forkedAt, []string{"main.go"}, repository.DiffContext{Lines: 3})
	require.NoError(t, err)
	assert.Empty(t, root.Parents)
	assert.Contains(t, root.Patch.Text, "new file mode")

	inHistory, err := reader.IsAncestor(ctx, forkedAt, head)
	require.NoError(t, err)
	assert.True(t, inHistory)
	onAnotherLine, err := reader.IsAncestor(ctx, target, head)
	require.NoError(t, err)
	assert.False(t, onAnotherLine)
}

func TestRepositoryReads_UnrelatedHistoriesHaveNoMergeBase(t *testing.T) {
	fixture, forkedAt := changeUnderReview(t)
	fixture.Git("checkout", "--quiet", "--orphan", "elsewhere")
	orphan := fixture.Commit("unrelated history")
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())

	_, err := reader.MergeBase(t.Context(), review.Revision(orphan), forkedAt)

	assert.ErrorIs(t, err, repository.ErrNoMergeBase)
}

func TestRepositoryReads_ARefThatNamesNothingIsAnError(t *testing.T) {
	fixture, _ := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())

	_, err := reader.Resolve(t.Context(), "no-such-branch")

	assert.ErrorIs(t, err, repository.ErrUnknownRef)
}

// Nothing is silently lost.
func TestRepositoryReads_TheRepositorysOwnDiffSettingsHideNothing(t *testing.T) {
	fixture, forkedAt := changeUnderReview(t)
	fixture.Git("config", "diff.interHunkContext", "5")
	fixture.Git("config", "diff.suppressBlankEmpty", "true")
	fixture.Git("config", "diff.noprefix", "true")
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	head, err := reader.Resolve(t.Context(), "change")
	require.NoError(t, err)

	hunks, err := reader.Hunks(t.Context(), forkedAt, head)

	require.NoError(t, err)
	paths := map[string]bool{}
	for _, hunk := range hunks {
		paths[hunk.Path] = true
	}
	assert.Len(t, paths, 8)
	assert.Contains(t, hunks, review.Hunk{Path: "near.txt", OldStart: 4, OldLines: 1, NewStart: 4, NewLines: 1})
}

func TestRepositoryReads_AnInheritedGitDirectoryDoesNotRedirectTheRead(t *testing.T) {
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_WORK_TREE", t.TempDir())

	fixture, forkedAt := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())

	content, err := reader.File(t.Context(), forkedAt, "main.go")

	require.NoError(t, err)
	assert.Equal(t, mainGo, string(content))
}

// A change cannot rewrite the rules it is reviewed under.
func TestRepositoryReads_AChangeCannotMarkItsOwnFilesAsNotToBeShown(t *testing.T) {
	fixture := integration_test.NewRepository(t)
	fixture.Write(".gitattributes", "lock.txt -diff\n")
	fixture.Write("lock.txt", "one\n")
	forkedAt := review.Revision(fixture.Commit("base"))
	fixture.Write(".gitattributes", "lock.txt -diff\nhidden.txt -diff\n")
	fixture.Write("hidden.txt", "needle\n")
	fixture.Write("lock.txt", "two\n")
	head := review.Revision(fixture.Commit("the change, checked out as a review would have it"))
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()

	hunks, err := reader.Hunks(ctx, forkedAt, head)
	require.NoError(t, err)
	assert.Contains(t, hunks, review.Hunk{Path: "hidden.txt", NewStart: 1, NewLines: 1})
	assert.Contains(t, hunks, review.Hunk{Path: "lock.txt"}, "what the repository already marked stays marked")

	patch, err := reader.Diff(ctx, forkedAt, head, []string{"hidden.txt"}, repository.DiffContext{Lines: 3})
	require.NoError(t, err)
	assert.Contains(t, patch.Text, "+needle")

	matches, err := reader.Search(ctx, head, "needle")
	require.NoError(t, err)
	assert.Equal(t, []repository.Match{{Path: "hidden.txt", Line: 1, Text: "needle"}}, matches)
}

// What the change adds to the attributes files is read at the head and not at
// the merge base, so a change cannot mark its own files at the revision the
// review trusts.
func TestRepositoryReads_AnAttributeIsReadAsTheRevisionHasIt(t *testing.T) {
	fixture := integration_test.NewRepository(t)
	fixture.Write(".gitattributes", "*.pb.go linguist-generated\n")
	fixture.Write("api.pb.go", "package api\n")
	base := review.Revision(fixture.Commit("base"))
	fixture.Write(".gitattributes", "*.pb.go linguist-generated\nhand.go linguist-generated=true\n")
	fixture.Write("hand.go", "package api\n")
	head := review.Revision(fixture.Commit("mark a hand-written file"))
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	paths := []string{"api.pb.go", "hand.go", "other.go"}

	atBase, err := reader.Attribute(t.Context(), base, "linguist-generated", paths)
	require.NoError(t, err)
	atHead, err := reader.Attribute(t.Context(), head, "linguist-generated", paths)
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"api.pb.go": "set"}, atBase)
	assert.Equal(t, map[string]string{"api.pb.go": "set", "hand.go": "true"}, atHead)
}

func TestRepositoryReads_ARevisionIsNeverReadAsAnOption(t *testing.T) {
	fixture, forkedAt := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()
	written := filepath.Join(t.TempDir(), "written-by-an-option")
	hostile := review.Revision("--output=" + written)

	_, err := reader.Hunks(ctx, hostile, forkedAt)
	assert.Error(t, err)
	_, err = reader.Diff(ctx, forkedAt, hostile, nil, repository.DiffContext{})
	assert.Error(t, err)
	_, err = reader.MergeBase(ctx, hostile, forkedAt)
	assert.Error(t, err)
	_, err = reader.File(ctx, hostile, "main.go")
	assert.Error(t, err)
	_, err = reader.List(ctx, hostile, "")
	assert.Error(t, err)
	_, err = reader.Files(ctx, hostile)
	assert.Error(t, err)
	_, err = reader.Fingerprints(ctx, hostile)
	assert.Error(t, err)
	_, err = reader.Search(ctx, hostile, "main")
	assert.Error(t, err)
	_, err = reader.History(ctx, hostile, "main.go", 1)
	assert.Error(t, err)
	_, err = reader.Blame(ctx, hostile, "main.go", 1, 1)
	assert.Error(t, err)
	_, err = reader.IsAncestor(ctx, hostile, forkedAt)
	assert.Error(t, err)
	_, err = reader.Show(ctx, hostile, nil, repository.DiffContext{})
	assert.Error(t, err)
	_, err = reader.Attribute(ctx, hostile, "linguist-generated", []string{"main.go"})
	assert.Error(t, err)

	assert.NoFileExists(t, written)
}

func TestRepositoryReads_AShallowCloneSaysSoWhenAskedForTheMergeBase(t *testing.T) {
	fixture, _ := changeUnderReview(t)
	shallow := t.TempDir()
	fixture.Git("clone", "--quiet", "--depth=1", "--no-single-branch", "file://"+fixture.Dir, shallow)
	reader := repository.NewGit(shallow, repository.Exec{}, logging.Nop())
	ctx := t.Context()
	head, err := reader.Resolve(ctx, "origin/change")
	require.NoError(t, err)
	target, err := reader.Resolve(ctx, "origin/main")
	require.NoError(t, err)

	_, err = reader.MergeBase(ctx, head, target)

	assert.ErrorIs(t, err, repository.ErrTooShallow)
}

func TestRepositoryReads_TraceFollowsABlockMovedWithinAFileAndToAnother(t *testing.T) {
	const (
		head     = "def head():\n    return \"the first block of the file\"\n"
		moved    = "def average(totals):\n    return sum(totals) / len(totals)\n\ndef discount(price, percent):\n    return price * percent / 100\n"
		tail     = "def tail():\n    return \"the last block of the file\"\n"
		constant = "X = 1\n"
	)
	fixture := integration_test.NewRepository(t)
	fixture.Write("orders.py", head+moved+tail)
	fixture.Write("rates.py", constant)
	from := review.Revision(fixture.Commit("blocks"))
	fixture.Write("orders.py", head+tail+moved)
	within := review.Revision(fixture.Commit("move a block down"))
	fixture.Write("orders.py", head+tail)
	fixture.Write("rates.py", constant+moved)
	across := review.Revision(fixture.Commit("move it to another file"))
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()

	down, err := reader.Trace(ctx, from, within, "orders.py")
	require.NoError(t, err)
	assert.Contains(t, down, repository.BlamedLine{Number: 5, Text: "def average(totals):", Commit: down[4].Commit, OriginalPath: "orders.py", OriginalLine: 3})

	away, err := reader.Trace(ctx, from, across, "rates.py")
	require.NoError(t, err)
	require.Len(t, away, 6, "the block and the line that was already there")
	for i, line := range away[1:] {
		assert.Equal(t, from, line.Commit.Revision)
		assert.Equal(t, "orders.py", line.OriginalPath)
		assert.Equal(t, 3+i, line.OriginalLine)
	}
}
