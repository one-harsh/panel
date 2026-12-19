package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

const (
	head   review.Revision = "a4d73d6e1f2b9c0d"
	target review.Revision = "tip"
	base   review.Revision = "base"
	staged review.Revision = "snapshot"
)

func committed() options { return options{head: "HEAD", target: "main"} }

func reading(t *testing.T, status repository.Status) (*repository.MockReader, *repository.MockWorktree) {
	reader := repository.NewMockReader(t)
	worktree := repository.NewMockWorktree(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil).Maybe()
	reader.EXPECT().Resolve(mock.Anything, "main").Return(target, nil).Maybe()
	worktree.EXPECT().Status(mock.Anything).Return(status, nil).Maybe()
	reader.EXPECT().MergeBase(mock.Anything, mock.Anything, target).Return(base, nil).Maybe()
	reader.EXPECT().Messages(mock.Anything, base, head).Return([]string{"Name the amount", "Add message Y\n\nFor the service."}, nil).Maybe()
	return reader, worktree
}

func TestCheckout_Read_ACommittedChangeIsItsHeadAgainstTheTarget(t *testing.T) {
	reader, worktree := reading(t, repository.Status{})
	var warned bytes.Buffer
	request, publisher, err := (&checkout{reader: reader, worktree: worktree, dir: "/work/orders", options: committed(), warn: &warned}).Read(t.Context())

	require.NoError(t, err)
	assert.Equal(t, review.Change{
		Repository:  "orders",
		Standing:    review.Standing{Head: head, MergeBase: base, Target: "main"},
		Description: "Name the amount\n\nAdd message Y\n\nFor the service.",
	}, request.Change)
	assert.Equal(t, target, request.BaseRevision)
	assert.Equal(t, head, publisher.(*terminalPublisher).reviewed)
	assert.Empty(t, warned.String())
}

func TestCheckout_Read_SaysUncommittedWorkIsNotReviewed(t *testing.T) {
	for name, status := range map[string]repository.Status{
		"staged": {Staged: true}, "unstaged": {Unstaged: true}, "untracked": {Untracked: true},
	} {
		t.Run(name, func(t *testing.T) {
			reader, worktree := reading(t, status)
			var warned bytes.Buffer

			_, _, err := (&checkout{reader: reader, worktree: worktree, dir: "/work/orders", options: committed(), warn: &warned}).Read(t.Context())

			require.NoError(t, err)
			assert.Equal(t, "panel: uncommitted changes are not reviewed; --staged reviews what is staged\n", warned.String())
		})
	}
}

func TestCheckout_Read_StagedWorkIsReviewedAsACommitOnTheHead(t *testing.T) {
	reader, worktree := reading(t, repository.Status{Staged: true, Unstaged: true})
	worktree.EXPECT().Staged(mock.Anything, head).Return(staged, nil).Once()
	o := committed()
	o.staged = true
	var warned bytes.Buffer
	request, publisher, err := (&checkout{reader: reader, worktree: worktree, dir: "/work/orders", options: o, warn: &warned}).Read(t.Context())

	require.NoError(t, err)
	assert.Equal(t, staged, request.Change.Standing.Head)
	assert.Equal(t, head, publisher.(*terminalPublisher).reviewed, "the head named is still the one checked for moving")
	assert.Equal(t, "panel: changes that are not staged are not reviewed\n", warned.String())
}

func TestCheckout_Read_StagedWorkOnAnyCommitButTheCheckedOutOneIsMisuse(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "other").Return("0th3r", nil)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil)
	o := committed()
	o.head, o.staged = "other", true

	_, _, err := (&checkout{reader: reader, worktree: repository.NewMockWorktree(t), dir: "/work/orders", options: o, warn: &bytes.Buffer{}}).Read(t.Context())

	require.ErrorAs(t, err, &misuse{})
	assert.ErrorContains(t, err, `--staged reviews what is staged on the checked-out commit, and "other" is not it`)
}

func TestCheckout_Read_AHeadThatIsNotThereIsMisuseNamingIt(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "featur").Return("", repository.ErrUnknownRef)
	o := committed()
	o.head = "featur"

	_, _, err := (&checkout{reader: reader, worktree: repository.NewMockWorktree(t), dir: "/work/orders", options: o, warn: &bytes.Buffer{}}).Read(t.Context())

	require.ErrorAs(t, err, &misuse{})
	assert.ErrorContains(t, err, `there is no "featur" to review`)
}

func TestCheckout_Read_NothingStagedReviewsNothing(t *testing.T) {
	reader, worktree := reading(t, repository.Status{})
	worktree.EXPECT().Staged(mock.Anything, head).Return("", repository.ErrNothingStaged).Once()
	o := committed()
	o.staged = true

	_, _, err := (&checkout{reader: reader, worktree: worktree, dir: "/work/orders", options: o, warn: &bytes.Buffer{}}).Read(t.Context())

	assert.ErrorIs(t, err, repository.ErrNothingStaged)
}

func TestCheckout_Read_ATargetThatIsNotThereIsMisuseNamingTheFlag(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil)
	reader.EXPECT().Resolve(mock.Anything, "main").Return("", repository.ErrUnknownRef)

	_, _, err := (&checkout{reader: reader, worktree: repository.NewMockWorktree(t), dir: "/work/orders", options: committed(), warn: &bytes.Buffer{}}).Read(t.Context())

	require.ErrorAs(t, err, &misuse{})
	assert.ErrorContains(t, err, `there is no "main" to review against; name the branch with --target`)
}

func TestCheckout_Read_ADescriptionFileIsTakenAsItIs(t *testing.T) {
	reader, worktree := reading(t, repository.Status{})
	file := filepath.Join(t.TempDir(), "description.md")
	require.NoError(t, os.WriteFile(file, []byte("Bulk discount, per #7.\n"), 0o600))
	o := committed()
	o.description = file

	request, _, err := (&checkout{reader: reader, worktree: worktree, dir: "/work/orders", options: o, warn: &bytes.Buffer{}}).Read(t.Context())

	require.NoError(t, err)
	assert.Equal(t, "Bulk discount, per #7.\n", request.Change.Description)
}

func TestCheckout_Read_ADescriptionFileThatCannotBeReadIsMisuse(t *testing.T) {
	reader, worktree := reading(t, repository.Status{})
	o := committed()
	o.description = filepath.Join(t.TempDir(), "missing.md")

	_, _, err := (&checkout{reader: reader, worktree: worktree, dir: "/work/orders", options: o, warn: &bytes.Buffer{}}).Read(t.Context())

	assert.ErrorAs(t, err, &misuse{})
}

func TestCheckout_Read_AReadThatFailsReviewsNothing(t *testing.T) {
	broken := errors.New("git is gone")
	for name, setup := range map[string]func(*repository.MockReader, *repository.MockWorktree){
		"the head": func(r *repository.MockReader, _ *repository.MockWorktree) {
			r.EXPECT().Resolve(mock.Anything, "HEAD").Return("", broken)
		},
		"the target": func(r *repository.MockReader, _ *repository.MockWorktree) {
			r.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil)
			r.EXPECT().Resolve(mock.Anything, "main").Return("", broken)
		},
		"the status": func(r *repository.MockReader, w *repository.MockWorktree) {
			r.EXPECT().Resolve(mock.Anything, mock.Anything).Return(head, nil)
			w.EXPECT().Status(mock.Anything).Return(repository.Status{}, broken)
		},
		"the merge base": func(r *repository.MockReader, w *repository.MockWorktree) {
			r.EXPECT().Resolve(mock.Anything, mock.Anything).Return(head, nil)
			w.EXPECT().Status(mock.Anything).Return(repository.Status{}, nil)
			r.EXPECT().MergeBase(mock.Anything, mock.Anything, mock.Anything).Return("", broken)
		},
		"the messages": func(r *repository.MockReader, w *repository.MockWorktree) {
			r.EXPECT().Resolve(mock.Anything, mock.Anything).Return(head, nil)
			w.EXPECT().Status(mock.Anything).Return(repository.Status{}, nil)
			r.EXPECT().MergeBase(mock.Anything, mock.Anything, mock.Anything).Return(base, nil)
			r.EXPECT().Messages(mock.Anything, base, head).Return(nil, broken)
		},
	} {
		t.Run(name, func(t *testing.T) {
			reader, worktree := repository.NewMockReader(t), repository.NewMockWorktree(t)
			setup(reader, worktree)

			_, _, err := (&checkout{reader: reader, worktree: worktree, dir: "/work/orders", options: committed(), warn: &bytes.Buffer{}}).Read(t.Context())

			assert.ErrorIs(t, err, broken)
		})
	}
}

func TestTerminalPublisher_SaysWhichCommitTheReviewIsOfWhenTheHeadHasMoved(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return("1a2b3c4d5e6f7a8b", nil)
	var out bytes.Buffer
	publisher := &terminalPublisher{herald: publishing(t), reader: reader, ref: "HEAD", reviewed: head, out: &out}

	err := publisher.Publish(t.Context(), artifact)

	require.NoError(t, err)
	assert.Equal(t, "\nHEAD has moved to 1a2b3c4d5e6f since; this review is of a4d73d6e1f2b.\n", out.String())
}

func TestTerminalPublisher_SaysNothingMoreWhenTheHeadHasNotMoved(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil)
	var out bytes.Buffer
	publisher := &terminalPublisher{herald: publishing(t), reader: reader, ref: "HEAD", reviewed: head, out: &out}

	err := publisher.Publish(t.Context(), artifact)

	require.NoError(t, err)
	assert.Empty(t, out.String())
}
