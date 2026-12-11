package repository

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/review"
)

func TestStatus_TellsStagedUnstagedAndUntrackedWorkApart(t *testing.T) {
	for name, tc := range map[string]struct {
		porcelain string
		want      Status
	}{
		"clean":               {"", Status{}},
		"staged":              {"M  a.go\x00", Status{Staged: true}},
		"unstaged":            {" M a.go\x00", Status{Unstaged: true}},
		"both":                {"MM a.go\x00", Status{Staged: true, Unstaged: true}},
		"untracked":           {"?? new.go\x00", Status{Untracked: true}},
		"a rename and a file": {"R  new.go\x00old.go\x00 D gone.go\x00", Status{Staged: true, Unstaged: true}},
	} {
		t.Run(name, func(t *testing.T) {
			git, runner := newGit(t)
			expectRun(runner, tc.porcelain, nil, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")

			status, err := git.Status(t.Context())

			require.NoError(t, err)
			assert.Equal(t, tc.want, status)
		})
	}
}

func TestStatus_AFailedReadIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitFailed, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")

	_, err := git.Status(t.Context())

	assert.ErrorIs(t, err, gitFailed)
}

func TestMessages_ReturnsEachCommitsMessageOldestFirst(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "Add a\n\nBecause.\n\x00Fix b\n\x00", nil,
		"log", "-z", "--no-color", "--no-merges", "--reverse", "--format=%B", noMoreOptions, "base..head", "--")

	messages, err := git.Messages(t.Context(), "base", "head")

	require.NoError(t, err)
	assert.Equal(t, []string{"Add a\n\nBecause.", "Fix b"}, messages)
}

func TestMessages_AFailedReadIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitFailed, "log", "-z", "--no-color", "--no-merges", "--reverse", "--format=%B", noMoreOptions, "base..head", "--")

	_, err := git.Messages(t.Context(), "base", "head")

	assert.ErrorIs(t, err, gitFailed)
}

func indexAt(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index")
	require.NoError(t, os.WriteFile(path, []byte("the index"), 0o600))
	return path
}

func expectWith(runner *MockRunner, env func([]string) bool, out string, err error, args ...string) {
	full := append(slices.Clone(everyCommand), args...)
	expected := make([]any, len(full))
	for i, arg := range full {
		expected[i] = arg
	}
	runner.EXPECT().RunWith(mock.Anything, repo, mock.MatchedBy(env), expected...).Return([]byte(out), err).Once()
}

func onACopyOfTheIndex(original string) func([]string) bool {
	return func(env []string) bool {
		if len(env) != 1 || !strings.HasPrefix(env[0], "GIT_INDEX_FILE=") {
			return false
		}
		copied := strings.TrimPrefix(env[0], "GIT_INDEX_FILE=")
		content, err := os.ReadFile(copied)
		return err == nil && copied != original && string(content) == "the index"
	}
}

func TestStaged_CommitsWhatIsStagedFromACopyOfTheIndex(t *testing.T) {
	git, runner := newGit(t)
	index := indexAt(t)
	expectRun(runner, "", nil, "ls-files", "--unmerged", "-z")
	expectRun(runner, index+"\n", nil, "rev-parse", "--path-format=absolute", "--git-path", "index")
	expectWith(runner, onACopyOfTheIndex(index), "tree2\n", nil, "write-tree")
	expectRun(runner, "tree1\n", nil, "rev-parse", "--verify", noMoreOptions, "head^{tree}")
	expectWith(runner, func(env []string) bool { return slices.Equal(env, snapshotIdentity) }, "snap\n", nil,
		"commit-tree", "--no-gpg-sign", "-p", "head", "-m", "Staged changes", "tree2")

	revision, err := git.Staged(t.Context(), "head")

	require.NoError(t, err)
	assert.Equal(t, review.Revision("snap"), revision)
	content, err := os.ReadFile(index)
	require.NoError(t, err)
	assert.Equal(t, "the index", string(content))
}

func TestStaged_NothingStagedIsSaid(t *testing.T) {
	git, runner := newGit(t)
	index := indexAt(t)
	expectRun(runner, "", nil, "ls-files", "--unmerged", "-z")
	expectRun(runner, index+"\n", nil, "rev-parse", "--path-format=absolute", "--git-path", "index")
	expectWith(runner, onACopyOfTheIndex(index), "tree1\n", nil, "write-tree")
	expectRun(runner, "tree1\n", nil, "rev-parse", "--verify", noMoreOptions, "head^{tree}")

	_, err := git.Staged(t.Context(), "head")

	assert.ErrorIs(t, err, ErrNothingStaged)
}

func TestStaged_AnUnfinishedMergeIsSaid(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "100644 abc 1\ta.go\x00", nil, "ls-files", "--unmerged", "-z")

	_, err := git.Staged(t.Context(), "head")

	assert.ErrorIs(t, err, ErrUnmerged)
}

func TestStaged_AFailingStepIsAnError(t *testing.T) {
	steps := []func(*MockRunner, string){
		func(r *MockRunner, _ string) { expectRun(r, "", gitFailed, "ls-files", "--unmerged", "-z") },
		func(r *MockRunner, _ string) {
			expectRun(r, "", gitFailed, "rev-parse", "--path-format=absolute", "--git-path", "index")
		},
		func(r *MockRunner, index string) {
			expectWith(r, onACopyOfTheIndex(index), "", gitFailed, "write-tree")
		},
		func(r *MockRunner, _ string) {
			expectRun(r, "", gitFailed, "rev-parse", "--verify", noMoreOptions, "head^{tree}")
		},
		func(r *MockRunner, _ string) {
			expectWith(r, func([]string) bool { return true }, "", gitFailed,
				"commit-tree", "--no-gpg-sign", "-p", "head", "-m", "Staged changes", "tree2")
		},
	}
	succeed := []func(*MockRunner, string){
		func(r *MockRunner, _ string) { expectRun(r, "", nil, "ls-files", "--unmerged", "-z") },
		func(r *MockRunner, index string) {
			expectRun(r, index+"\n", nil, "rev-parse", "--path-format=absolute", "--git-path", "index")
		},
		func(r *MockRunner, index string) {
			expectWith(r, onACopyOfTheIndex(index), "tree2\n", nil, "write-tree")
		},
		func(r *MockRunner, _ string) {
			expectRun(r, "tree1\n", nil, "rev-parse", "--verify", noMoreOptions, "head^{tree}")
		},
	}
	names := []string{"finding conflicts", "locating the index", "writing the tree", "reading the head's tree", "making the commit"}
	for failing := range steps {
		t.Run(names[failing], func(t *testing.T) {
			git, runner := newGit(t)
			index := indexAt(t)
			for _, step := range succeed[:failing] {
				step(runner, index)
			}
			steps[failing](runner, index)

			_, err := git.Staged(context.WithoutCancel(t.Context()), "head")

			assert.ErrorIs(t, err, gitFailed)
		})
	}
}

func TestStaged_AnIndexThatCannotBeReadIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", nil, "ls-files", "--unmerged", "-z")
	expectRun(runner, filepath.Join(t.TempDir(), "missing")+"\n", nil, "rev-parse", "--path-format=absolute", "--git-path", "index")

	_, err := git.Staged(t.Context(), "head")

	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestToplevel_IsWhereTheCheckoutStarts(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "/work/orders\n", nil, "rev-parse", "--show-toplevel")

	top, err := git.Toplevel(t.Context())

	require.NoError(t, err)
	assert.Equal(t, "/work/orders", top)
}

func TestToplevel_OutsideACheckoutIsAnError(t *testing.T) {
	git, runner := newGit(t)
	expectRun(runner, "", gitFailed, "rev-parse", "--show-toplevel")

	_, err := git.Toplevel(t.Context())

	assert.ErrorIs(t, err, gitFailed)
}
