package scenarios

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

func read(t *testing.T, dir, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, path))
	require.NoError(t, err)
	return string(content)
}

func TestStaged_ReviewsWhatIsStagedAndLeavesTheCheckoutAsItWas(t *testing.T) {
	fixture := integration_test.NewRepository(t)
	fixture.Write("a.txt", "one\n")
	head := review.Revision(fixture.Commit("base"))
	fixture.Write("a.txt", "two\n")
	fixture.Git("add", "a.txt")
	fixture.Write("a.txt", "three\n")
	fixture.Write("new.txt", "untracked\n")
	index := read(t, fixture.Dir, ".git/index")
	git := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()

	status, err := git.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, repository.Status{Staged: true, Unstaged: true, Untracked: true}, status)

	snapshot, err := git.Staged(ctx, head)
	require.NoError(t, err)

	staged, err := git.File(ctx, snapshot, "a.txt")
	require.NoError(t, err)
	assert.Equal(t, "two\n", string(staged), "what is staged, not what is in the working tree")
	assert.Equal(t, string(head), fixture.Git("rev-parse", string(snapshot)+"^"))
	assert.Equal(t, index, read(t, fixture.Dir, ".git/index"), "the index is untouched")
	assert.Equal(t, "three\n", read(t, fixture.Dir, "a.txt"), "the working tree is untouched")
	assert.Equal(t, string(head), fixture.Git("rev-parse", "HEAD"), "the branch is untouched")

	again, err := git.Staged(ctx, head)
	require.NoError(t, err)
	assert.Equal(t, snapshot, again, "the same staged work is the same commit")
}

func TestStaged_NothingStagedOrAnUnfinishedMergeIsSaid(t *testing.T) {
	fixture := integration_test.NewRepository(t)
	fixture.Write("a.txt", "one\n")
	head := review.Revision(fixture.Commit("base"))
	git := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())

	_, err := git.Staged(t.Context(), head)
	assert.ErrorIs(t, err, repository.ErrNothingStaged)

	fixture.Git("checkout", "--quiet", "-b", "other")
	fixture.Write("a.txt", "theirs\n")
	fixture.Commit("theirs")
	fixture.Git("checkout", "--quiet", "main")
	fixture.Write("a.txt", "ours\n")
	ours := review.Revision(fixture.Commit("ours"))
	_, err = fixture.Attempt("merge", "--quiet", "other")
	require.Error(t, err, "the merge stops on its conflict")

	_, err = git.Staged(t.Context(), ours)
	assert.ErrorIs(t, err, repository.ErrUnmerged)
}

func TestMessages_ReadsABranchsOwnCommitsOldestFirstWithoutItsMerges(t *testing.T) {
	fixture := integration_test.NewRepository(t)
	fixture.Write("a.txt", "one\n")
	fixture.Commit("base")
	fixture.Git("checkout", "--quiet", "-b", "feature")
	fixture.Write("a.txt", "two\n")
	fixture.Commit("Raise a to two\n\nBecause two is needed.")
	fixture.Git("checkout", "--quiet", "main")
	fixture.Write("b.txt", "elsewhere\n")
	fixture.Commit("Add b on main")
	fixture.Git("checkout", "--quiet", "feature")
	fixture.Git("merge", "--quiet", "--no-edit", "main")
	fixture.Write("a.txt", "three\n")
	head := review.Revision(fixture.Commit("Raise a to three"))
	base := review.Revision(fixture.Git("merge-base", "main", string(head)))
	git := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())

	messages, err := git.Messages(t.Context(), base, head)

	require.NoError(t, err)
	assert.Equal(t, []string{"Raise a to two\n\nBecause two is needed.", "Raise a to three"}, messages)
}
