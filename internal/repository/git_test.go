package repository

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
)

const repo = "/repo"

var diffFlags = []string{
	"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--find-renames", "--src-prefix=a/", "--dst-prefix=b/",
	"--ignore-submodules=none", "--submodule=short",
}

func diffWith(rest ...string) []string { return append(slices.Clone(diffFlags), rest...) }

var (
	gitFailed  = &ExitError{Code: 128, Stderr: "fatal: bad object"}
	gitNoMatch = &ExitError{Code: 1}
)

func newGit(t *testing.T) (*Git, *MockRunner) {
	runner := NewMockRunner(t)
	return NewGit(repo, runner, logging.Nop()), runner
}

func expectRun(runner *MockRunner, out string, err error, args ...string) {
	expectCommand(runner, everyCommand, out, err, args)
}

func expectRunReadingAttributesAt(runner *MockRunner, tree, out string, err error, args ...string) {
	expectCommand(runner, append(slices.Clone(everyCommand), "--attr-source="+tree), out, err, args)
}

func expectCommand(runner *MockRunner, global []string, out string, err error, args []string) {
	full := append(slices.Clone(global), args...)
	expected := make([]any, len(full))
	for i, arg := range full {
		expected[i] = arg
	}
	runner.EXPECT().Run(mock.Anything, repo, expected...).Return([]byte(out), err).Once()
}

func TestResolve_ReturnsTheCommitARefNames(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "abc123\n", nil, "rev-parse", "--verify", "--quiet", "--end-of-options", "main^{commit}")

	revision, err := git.Resolve(t.Context(), "main")

	require.NoError(t, err)
	assert.Equal(t, review.Revision("abc123"), revision)
}

func TestResolve_ARefThatNamesNothingIsNamedAsSuch(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitNoMatch, "rev-parse", "--verify", "--quiet", "--end-of-options", "nope^{commit}")

	_, err := git.Resolve(t.Context(), "nope")

	assert.ErrorIs(t, err, ErrUnknownRef)
}

func TestResolve_AFailureIsNotMistakenForAnUnknownRef(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitFailed, "rev-parse", "--verify", "--quiet", "--end-of-options", "main^{commit}")

	_, err := git.Resolve(t.Context(), "main")

	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrUnknownRef)
}

func TestMergeBase_ReturnsTheCommonAncestor(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "m1\n", nil, "merge-base", "--end-of-options", "h1", "t1")

	revision, err := git.MergeBase(t.Context(), "h1", "t1")

	require.NoError(t, err)
	assert.Equal(t, review.Revision("m1"), revision)
}

func TestMergeBase_UnrelatedHistoriesAreNamedAsSuch(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitNoMatch, "merge-base", "--end-of-options", "h1", "t1")
	expectRun(runner, "false\n", nil, "rev-parse", "--is-shallow-repository")

	_, err := git.MergeBase(t.Context(), "h1", "t1")

	assert.ErrorIs(t, err, ErrNoMergeBase)
}

func TestMergeBase_AShallowCloneIsNotMistakenForUnrelatedHistories(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitNoMatch, "merge-base", "--end-of-options", "h1", "t1")
	expectRun(runner, "true\n", nil, "rev-parse", "--is-shallow-repository")

	_, err := git.MergeBase(t.Context(), "h1", "t1")

	assert.ErrorIs(t, err, ErrTooShallow)
	assert.NotErrorIs(t, err, ErrNoMergeBase)
}

func TestMergeBase_WhenItCannotTellWhetherTheCloneIsShallowThatIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitNoMatch, "merge-base", "--end-of-options", "h1", "t1")
	expectRun(runner, "", gitFailed, "rev-parse", "--is-shallow-repository")

	_, err := git.MergeBase(t.Context(), "h1", "t1")

	assert.ErrorIs(t, err, error(gitFailed))
	assert.NotErrorIs(t, err, ErrNoMergeBase)
}

func TestMergeBase_AFailureIsNotMistakenForUnrelatedHistories(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitFailed, "merge-base", "--end-of-options", "h1", "t1")

	_, err := git.MergeBase(t.Context(), "h1", "t1")

	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoMergeBase)
}

func TestHunks_ComparesToAgainstFromWithNoContext(t *testing.T) {
	git, runner := newGit(t)
	diff := lines("diff --git a/a.go b/a.go", "--- a/a.go", "+++ b/a.go", "@@ -1 +1 @@", "-x", "+y")
	expectRunReadingAttributesAt(runner, "m1", diff, nil, diffWith("--unified=0", "--inter-hunk-context=0", "--end-of-options", "m1", "h1", "--")...)

	hunks, err := git.Hunks(t.Context(), "m1", "h1")

	require.NoError(t, err)
	assert.Equal(t, []review.Hunk{{Path: "a.go", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1}}, hunks)
}

func TestHunks_AFailedDiffIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRunReadingAttributesAt(runner, "m1", "", gitFailed, diffWith("--unified=0", "--inter-hunk-context=0", "--end-of-options", "m1", "h1", "--")...)

	_, err := git.Hunks(t.Context(), "m1", "h1")

	assert.ErrorIs(t, err, error(gitFailed))
}

func TestDiff_IsLimitedToTheGivenPaths(t *testing.T) {
	git, runner := newGit(t)
	expectRunReadingAttributesAt(runner, "m1", "", nil, diffWith("--unified=3", "--end-of-options", "m1", "h1", "--", "a.go", "dir/b.go")...)

	patch, err := git.Diff(t.Context(), "m1", "h1", []string{"a.go", "dir/b.go"}, DiffContext{Lines: 3})

	require.NoError(t, err)
	assert.Equal(t, Patch{}, patch)
}

// What a diff shows on each side is every line its hunks span, and a renamed
// file's old lines are under its old path.
func TestDiff_SaysWhichLinesItShowsOnEachSide(t *testing.T) {
	git, runner := newGit(t)
	diff := strings.Join([]string{
		"diff --git a/old.go b/new.go",
		"similarity index 80%",
		"rename from old.go",
		"rename to new.go",
		"--- a/old.go",
		"+++ b/new.go",
		"@@ -4,3 +4,4 @@ func A() {",
		" kept",
		"-gone",
		"+came",
		"+also",
		" kept",
		"diff --git a/added.go b/added.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/added.go",
		"@@ -0,0 +1 @@",
		"+package a",
		"",
	}, "\n")
	expectRunReadingAttributesAt(runner, "m1", diff, nil, diffWith("--unified=0", "--function-context", "--end-of-options", "m1", "h1", "--")...)

	patch, err := git.Diff(t.Context(), "m1", "h1", nil, DiffContext{WholeFunction: true})

	require.NoError(t, err)
	assert.Equal(t, Patch{
		Text: diff,
		Old:  []review.CodeRef{{Path: "old.go", StartLine: 4, EndLine: 6}},
		New:  []review.CodeRef{{Path: "new.go", StartLine: 4, EndLine: 7}, {Path: "added.go", StartLine: 1, EndLine: 1}},
	}, patch)
}

func TestDiff_ADiffItCannotReadIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRunReadingAttributesAt(runner, "m1", "diff --git a/a.go b/a.go\n@@ nonsense @@\n", nil, diffWith("--unified=3", "--end-of-options", "m1", "h1", "--")...)

	_, err := git.Diff(t.Context(), "m1", "h1", nil, DiffContext{Lines: 3})

	assert.ErrorContains(t, err, "unexpected hunk header")
}

func TestFile_ReturnsTheContentAtThatRevision(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "100644 blob b10b\tdir/a.go\x00", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1", "--", "dir/a.go")
	expectRun(runner, "package a\n", nil, "cat-file", "blob", "b10b")

	content, err := git.File(t.Context(), "h1", "dir/a.go")

	require.NoError(t, err)
	assert.Equal(t, "package a\n", string(content))
}

func TestFile_APathThatIsNotThereIsNotFound(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1", "--", "gone.go")

	_, err := git.File(t.Context(), "h1", "gone.go")

	assert.ErrorIs(t, err, ErrNotFound)
}

// Unreadable is never absent.
func TestFile_AReadThatFailedIsNotMistakenForAMissingPath(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitFailed, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1", "--", "a.go")

	_, err := git.File(t.Context(), "h1", "a.go")

	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNotFound)
}

func TestFile_ADirectoryIsNotAFile(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "040000 tree 7ee\tdir\x00", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1", "--", "dir")

	_, err := git.File(t.Context(), "h1", "dir")

	assert.ErrorIs(t, err, ErrNotAFile)
}

func TestFile_TheRootIsNotAFile(t *testing.T) {
	git, _ := newGit(t)

	_, err := git.File(t.Context(), "h1", "")

	assert.ErrorIs(t, err, ErrNotAFile)
}

func TestFile_AContentReadThatFailedIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "100644 blob b10b\ta.go\x00", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1", "--", "a.go")
	expectRun(runner, "", gitFailed, "cat-file", "blob", "b10b")

	_, err := git.File(t.Context(), "h1", "a.go")

	assert.ErrorIs(t, err, error(gitFailed))
}

func TestList_MarksDirectoriesWithATrailingSlash(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "040000 tree 7ee\tdocs\x00100644 blob b10b\tmain.go\x00", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1")

	names, err := git.List(t.Context(), "h1", "")

	require.NoError(t, err)
	assert.Equal(t, []string{"docs/", "main.go"}, names)
}

func TestList_ListsInsideANamedDirectory(t *testing.T) {
	for _, dir := range []string{"docs", "docs/"} {
		t.Run(dir, func(t *testing.T) {
			git, runner := newGit(t)
			expectRun(runner, "100644 blob b10b\tdocs/guide.md\x00", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1", "--", "docs/")

			names, err := git.List(t.Context(), "h1", dir)

			require.NoError(t, err)
			assert.Equal(t, []string{"docs/guide.md"}, names)
		})
	}
}

func TestList_ADirectoryThatIsNotThereIsNotFound(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1", "--", "nope/")

	_, err := git.List(t.Context(), "h1", "nope")

	assert.ErrorIs(t, err, ErrNotFound)
}

func TestList_AnEmptyRootIsNotAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1")

	names, err := git.List(t.Context(), "h1", "")

	require.NoError(t, err)
	assert.Empty(t, names)
}

func TestList_AnEntryItCannotReadIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "not an entry\x00", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1")

	_, err := git.List(t.Context(), "h1", "")

	assert.ErrorContains(t, err, "tree entry")
}

func TestFiles_ListsEveryFileAtTheRevisionButNotSubmodules(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "100644 blob b10b\tdocs/guide.md\x00160000 commit c0de\tvendor/lib\x00100644 blob b11b\tmain.go\x00", nil,
		"ls-tree", "-r", "-z", "--full-tree", "--end-of-options", "h1")

	names, err := git.Files(t.Context(), "h1")

	require.NoError(t, err)
	assert.Equal(t, []string{"docs/guide.md", "main.go"}, names)
}

func TestFiles_AFailedOrUnreadableListingIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitFailed, "ls-tree", "-r", "-z", "--full-tree", "--end-of-options", "h1")
	expectRun(runner, "not an entry\x00", nil, "ls-tree", "-r", "-z", "--full-tree", "--end-of-options", "h2")

	_, err := git.Files(t.Context(), "h1")
	assert.ErrorIs(t, err, gitFailed)

	_, err = git.Files(t.Context(), "h2")
	assert.ErrorContains(t, err, "tree entry")
}

func TestSearch_ReturnsEachMatchingLine(t *testing.T) {
	git, runner := newGit(t)
	out := "h1:main.go\x003\x00func main() {\nh1:dir/a b.go\x0012\x00\tmain()\n"
	expectRunReadingAttributesAt(runner, emptyTreeSHA1, out, nil, "grep", "--no-color", "-n", "-I", "-z", "-E", "-e", "main\\(", "--end-of-options", "h1", "--")

	matches, err := git.Search(t.Context(), "h1", "main\\(")

	require.NoError(t, err)
	assert.Equal(t, []Match{
		{Path: "main.go", Line: 3, Text: "func main() {"},
		{Path: "dir/a b.go", Line: 12, Text: "\tmain()"},
	}, matches)
}

func TestSearch_NoMatchIsAnAnswerNotAFailure(t *testing.T) {
	git, runner := newGit(t)
	expectRunReadingAttributesAt(runner, emptyTreeSHA1, "", gitNoMatch, "grep", "--no-color", "-n", "-I", "-z", "-E", "-e", "nothing", "--end-of-options", "h1", "--")

	matches, err := git.Search(t.Context(), "h1", "nothing")

	require.NoError(t, err)
	assert.Empty(t, matches)
}

func TestSearch_AFailedSearchIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRunReadingAttributesAt(runner, emptyTreeSHA1, "", gitFailed, "grep", "--no-color", "-n", "-I", "-z", "-E", "-e", "(", "--end-of-options", "h1", "--")

	_, err := git.Search(t.Context(), "h1", "(")

	assert.ErrorIs(t, err, error(gitFailed))
}

func TestSearch_OutputItCannotReadIsAnError(t *testing.T) {
	for name, out := range map[string]string{
		"a line with no fields":      "h1:main.go\n",
		"a line number not a number": "h1:main.go\x00x\x00text\n",
	} {
		t.Run(name, func(t *testing.T) {
			git, runner := newGit(t)
			expectRunReadingAttributesAt(runner, emptyTreeSHA1, out, nil, "grep", "--no-color", "-n", "-I", "-z", "-E", "-e", "p", "--end-of-options", "h1", "--")

			_, err := git.Search(t.Context(), "h1", "p")

			assert.ErrorContains(t, err, "unexpected line")
		})
	}
}

func TestExitError_SaysHowGitEnded(t *testing.T) {
	err := &ExitError{Code: 128, Stderr: "fatal: bad object\n"}

	assert.Equal(t, "git exited 128: fatal: bad object", err.Error())
	assert.True(t, exitedWith(errors.Join(errors.New("wrapped"), err), 128))
}

func TestDiff_AFailedDiffIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRunReadingAttributesAt(runner, "m1", "", gitFailed, diffWith("--unified=3", "--end-of-options", "m1", "h1", "--")...)

	_, err := git.Diff(t.Context(), "m1", "h1", nil, DiffContext{Lines: 3})

	assert.ErrorIs(t, err, error(gitFailed))
}

func TestFile_AnEntryItCannotReadIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "not an entry\x00", nil, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1", "--", "a.go")

	_, err := git.File(t.Context(), "h1", "a.go")

	assert.ErrorContains(t, err, "tree entry")
}

// Unreadable is never absent.
func TestList_AListingThatFailedIsNotMistakenForAMissingDirectory(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitFailed, "ls-tree", "-z", "--full-tree", "--end-of-options", "h1", "--", "docs/")

	_, err := git.List(t.Context(), "h1", "docs")

	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNotFound)
}

func TestSearch_APathMayHoldANewline(t *testing.T) {
	git, runner := newGit(t)
	out := "h1:odd\nname.txt\x001\x00needle\nh1:main.go\x007\x00needle too\n"
	expectRunReadingAttributesAt(runner, emptyTreeSHA1, out, nil, "grep", "--no-color", "-n", "-I", "-z", "-E", "-e", "needle", "--end-of-options", "h1", "--")

	matches, err := git.Search(t.Context(), "h1", "needle")

	require.NoError(t, err)
	assert.Equal(t, []Match{
		{Path: "odd\nname.txt", Line: 1, Text: "needle"},
		{Path: "main.go", Line: 7, Text: "needle too"},
	}, matches)
}

func TestSearch_TakesNoAttributesInASHA256RepositoryEither(t *testing.T) {
	git, runner := newGit(t)
	at := review.Revision(strings.Repeat("a", 64))
	expectRunReadingAttributesAt(runner, emptyTreeSHA256, "", gitNoMatch,
		"grep", "--no-color", "-n", "-I", "-z", "-E", "-e", "p", "--end-of-options", string(at), "--")

	_, err := git.Search(t.Context(), at, "p")

	require.NoError(t, err)
}

func TestFile_ADirectoryNamedWithItsSlashIsNotReadAsTheFileInside(t *testing.T) {
	git, _ := newGit(t)

	_, err := git.File(t.Context(), "h1", "docs/")

	assert.ErrorIs(t, err, ErrNotAFile)
}

func historyOf(path string) []string {
	return []string{"log", "-z", "--no-color", "--format=%H%x00%aI%x00%an%x00%s", "--max-count=5", noMoreOptions, "head", "--", path}
}

func TestHistory_ReturnsTheCommitsThatTouchedAPathNewestFirst(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "c2\x002026-12-08T10:00:00Z\x00Ada\x00Fix the bound\x00c1\x002026-12-07T10:00:00Z\x00Bo\x00\x00", nil, historyOf("a.go")...)

	commits, err := git.History(t.Context(), "head", "a.go", 5)

	require.NoError(t, err)
	assert.Equal(t, []Commit{
		{Revision: "c2", Date: "2026-12-08T10:00:00Z", Author: "Ada", Subject: "Fix the bound"},
		{Revision: "c1", Date: "2026-12-07T10:00:00Z", Author: "Bo"},
	}, commits)
}

func TestHistory_APathNothingTouchedHasNoHistory(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", nil, historyOf("nowhere.go")...)

	commits, err := git.History(t.Context(), "head", "nowhere.go", 5)

	require.NoError(t, err)
	assert.Empty(t, commits)
}

func TestHistory_AFailedReadIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitFailed, historyOf("a.go")...)

	_, err := git.History(t.Context(), "head", "a.go", 5)

	assert.ErrorIs(t, err, gitFailed)
}

func TestHistory_OutputItCannotReadIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "c2\x002026-12-08T10:00:00Z\x00", nil, historyOf("a.go")...)

	_, err := git.History(t.Context(), "head", "a.go", 5)

	assert.ErrorContains(t, err, "unexpected output")
}
