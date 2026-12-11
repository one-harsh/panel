package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func TestPrepare_ACommittedChangeIsItsHeadAgainstTheTarget(t *testing.T) {
	reader, worktree := reading(t, repository.Status{})
	var warned bytes.Buffer

	p, err := prepare(t.Context(), reader, worktree, "/work/orders", committed(), &warned)

	require.NoError(t, err)
	assert.Equal(t, review.Change{
		Repository:  "orders",
		Standing:    review.Standing{Head: head, MergeBase: base, Target: "main"},
		Description: "Name the amount\n\nAdd message Y\n\nFor the service.",
	}, p.request.Change)
	assert.Equal(t, target, p.request.BaseRevision)
	assert.Equal(t, head, p.head)
	assert.Empty(t, warned.String())
}

func TestPrepare_SaysUncommittedWorkIsNotReviewed(t *testing.T) {
	for name, status := range map[string]repository.Status{
		"staged": {Staged: true}, "unstaged": {Unstaged: true}, "untracked": {Untracked: true},
	} {
		t.Run(name, func(t *testing.T) {
			reader, worktree := reading(t, status)
			var warned bytes.Buffer

			_, err := prepare(t.Context(), reader, worktree, "/work/orders", committed(), &warned)

			require.NoError(t, err)
			assert.Equal(t, "panel: uncommitted changes are not reviewed; --staged reviews what is staged\n", warned.String())
		})
	}
}

func TestPrepare_StagedWorkIsReviewedAsACommitOnTheHead(t *testing.T) {
	reader, worktree := reading(t, repository.Status{Staged: true, Unstaged: true})
	worktree.EXPECT().Staged(mock.Anything, head).Return(staged, nil).Once()
	o := committed()
	o.staged = true
	var warned bytes.Buffer

	p, err := prepare(t.Context(), reader, worktree, "/work/orders", o, &warned)

	require.NoError(t, err)
	assert.Equal(t, staged, p.request.Change.Standing.Head)
	assert.Equal(t, head, p.head, "the head named is still the one checked for moving")
	assert.Equal(t, "panel: changes that are not staged are not reviewed\n", warned.String())
}

func TestPrepare_StagedWorkOnAnyCommitButTheCheckedOutOneIsMisuse(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "other").Return("0th3r", nil)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil)
	o := committed()
	o.head, o.staged = "other", true

	_, err := prepare(t.Context(), reader, repository.NewMockWorktree(t), "/work/orders", o, &bytes.Buffer{})

	require.ErrorAs(t, err, &misuse{})
	assert.ErrorContains(t, err, `--staged reviews what is staged on the checked-out commit, and "other" is not it`)
}

func TestPrepare_AHeadThatIsNotThereIsMisuseNamingIt(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "featur").Return("", repository.ErrUnknownRef)
	o := committed()
	o.head = "featur"

	_, err := prepare(t.Context(), reader, repository.NewMockWorktree(t), "/work/orders", o, &bytes.Buffer{})

	require.ErrorAs(t, err, &misuse{})
	assert.ErrorContains(t, err, `there is no "featur" to review`)
}

func TestPrepare_NothingStagedReviewsNothing(t *testing.T) {
	reader, worktree := reading(t, repository.Status{})
	worktree.EXPECT().Staged(mock.Anything, head).Return("", repository.ErrNothingStaged).Once()
	o := committed()
	o.staged = true

	_, err := prepare(t.Context(), reader, worktree, "/work/orders", o, &bytes.Buffer{})

	assert.ErrorIs(t, err, repository.ErrNothingStaged)
}

func TestPrepare_ATargetThatIsNotThereIsMisuseNamingTheFlag(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil)
	reader.EXPECT().Resolve(mock.Anything, "main").Return("", repository.ErrUnknownRef)

	_, err := prepare(t.Context(), reader, repository.NewMockWorktree(t), "/work/orders", committed(), &bytes.Buffer{})

	require.ErrorAs(t, err, &misuse{})
	assert.ErrorContains(t, err, `there is no "main" to review against; name the branch with --target`)
}

func TestPrepare_ADescriptionFileIsTakenAsItIs(t *testing.T) {
	reader, worktree := reading(t, repository.Status{})
	file := filepath.Join(t.TempDir(), "description.md")
	require.NoError(t, os.WriteFile(file, []byte("Bulk discount, per #7.\n"), 0o600))
	o := committed()
	o.description = file

	p, err := prepare(t.Context(), reader, worktree, "/work/orders", o, &bytes.Buffer{})

	require.NoError(t, err)
	assert.Equal(t, "Bulk discount, per #7.\n", p.request.Change.Description)
}

func TestPrepare_ADescriptionFileThatCannotBeReadIsMisuse(t *testing.T) {
	reader, worktree := reading(t, repository.Status{})
	o := committed()
	o.description = filepath.Join(t.TempDir(), "missing.md")

	_, err := prepare(t.Context(), reader, worktree, "/work/orders", o, &bytes.Buffer{})

	assert.ErrorAs(t, err, &misuse{})
}

func TestPrepare_AReadThatFailsReviewsNothing(t *testing.T) {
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

			_, err := prepare(t.Context(), reader, worktree, "/work/orders", committed(), &bytes.Buffer{})

			assert.ErrorIs(t, err, broken)
		})
	}
}

var artifact = review.Artifact{Version: review.ArtifactVersion, Summary: "One unrounded amount."}

func publishing(t *testing.T) *MockPublisher {
	publisher := NewMockPublisher(t)
	publisher.EXPECT().Publish(mock.Anything, artifact).Return(nil).Once()
	return publisher
}

func TestFinish_PublishesWritesTheArtifactAndSaysWhereTheTranscriptIs(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil)
	o := committed()
	o.artifact = filepath.Join(t.TempDir(), "review.json")
	var out bytes.Buffer

	err := finish(t.Context(), reader, []Publisher{publishing(t)}, artifact, prepared{head: head}, o, "/var/lib/panel/t.jsonl", &out)

	require.NoError(t, err)
	assert.Equal(t, "\nTranscript: /var/lib/panel/t.jsonl\n", out.String())
	written, err := os.ReadFile(o.artifact)
	require.NoError(t, err)
	var decoded review.Artifact
	require.NoError(t, json.Unmarshal(written, &decoded))
	assert.Equal(t, artifact.Summary, decoded.Summary)
}

func TestFinish_SaysWhichCommitTheReviewIsOfWhenTheHeadHasMoved(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return("1a2b3c4d5e6f7a8b", nil)
	var out bytes.Buffer

	err := finish(t.Context(), reader, []Publisher{publishing(t)}, artifact, prepared{head: head}, committed(), "", &out)

	require.NoError(t, err)
	assert.Equal(t, "\nHEAD has moved to 1a2b3c4d5e6f since; this review is of a4d73d6e1f2b.\n", out.String())
}

func TestFinish_APublisherThatFailsIsAnError(t *testing.T) {
	publisher := NewMockPublisher(t)
	publisher.EXPECT().Publish(mock.Anything, artifact).Return(errors.New("the terminal is gone")).Once()

	err := finish(t.Context(), repository.NewMockReader(t), []Publisher{publisher}, artifact, prepared{head: head}, committed(), "", &bytes.Buffer{})

	assert.ErrorContains(t, err, "the terminal is gone")
}

func TestFinish_AnArtifactThatCannotBeWrittenIsAnErrorAndNothingIsPublished(t *testing.T) {
	o := committed()
	o.artifact = filepath.Join(t.TempDir(), "missing", "review.json")

	err := finish(t.Context(), repository.NewMockReader(t), []Publisher{NewMockPublisher(t)}, artifact, prepared{head: head}, o, "", &bytes.Buffer{})

	assert.ErrorContains(t, err, "the artifact")
}

func TestFinish_TheArtifactIsItsOwnersAlone(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil)
	o := committed()
	o.artifact = filepath.Join(t.TempDir(), "review.json")

	require.NoError(t, finish(t.Context(), reader, []Publisher{publishing(t)}, artifact, prepared{head: head}, o, "", &bytes.Buffer{}))

	info, err := os.Stat(o.artifact)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestTranscriptName_SortsByTimeAndNamesTheCommit(t *testing.T) {
	started := time.Date(2026, 12, 10, 19, 4, 12, 0, time.FixedZone("PST", -8*60*60))

	assert.Equal(t, "20261211T030412Z-a4d73d6e1f2b.jsonl", transcriptName(started, head))
	assert.Equal(t, "20261211T030412Z-short.jsonl", transcriptName(started, "short"))
}

func TestFinish_PublishesToEachInTurnAndStopsAtOneThatFails(t *testing.T) {
	report, terminal := NewMockPublisher(t), NewMockPublisher(t)
	report.EXPECT().Publish(mock.Anything, artifact).Return(errors.New("the disk is full")).Once()

	err := finish(t.Context(), repository.NewMockReader(t), []Publisher{report, terminal}, artifact, prepared{head: head}, committed(), "", &bytes.Buffer{})

	assert.ErrorContains(t, err, "the disk is full")
}

func TestReportFile_IsWrittenWholeAndItsOwnersAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.md")

	written, err := reportFile{path}.Write([]byte("# Blocked\n"))

	require.NoError(t, err)
	assert.Equal(t, 10, written)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "# Blocked\n", string(content))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	_, err = reportFile{filepath.Join(t.TempDir(), "missing", "review.md")}.Write([]byte("x"))
	assert.ErrorContains(t, err, "the report")
}
