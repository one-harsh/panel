package contract_test

import (
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/adapter"
	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

const (
	head      = surfacev1.Revision("9f2c0000000000000000000000000000000000aa")
	mergeBase = surfacev1.Revision("41ab000000000000000000000000000000000000")
)

var (
	path   = "orders.py"
	anchor = surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}
	change = surfacev1.Change{Repository: "acme/shop", Head: head, Target: "main", MergeBase: mergeBase}
	pr     = github.PullRequest{Open: true, Head: head, Target: "main", Description: "Round every amount."}
	asked  = surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1, surfacev1.Version1_1}, Repository: "acme/shop", Change: "42"}
)

func served(t *testing.T, host adapter.Host) *client.Client {
	t.Helper()
	return serving(t, adapter.New(host, io.Discard))
}

func TestSession_AReviewReadsThePullRequestAndIsPublishedOnce(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{Issues: true, Checks: true}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Times(3)
	host.EXPECT().MergeBase(mock.Anything, "main", head).Return(mergeBase, nil).Twice()
	host.EXPECT().Discussion(mock.Anything, pr).Return(nil, nil).Once()
	host.EXPECT().ClosingIssues(mock.Anything, 42).Return(nil, nil).Once()
	host.EXPECT().Checks(mock.Anything, head).Return([]surfacev1.Check{{Name: "build", State: surfacev1.CheckStateSuccess, Summary: "Built"}}, nil).Once()
	calling := served(t, host)

	initialized, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	assert.Equal(t, surfacev1.Version1_1, initialized.Version)
	assert.Nil(t, initialized.Capabilities.Threads, "every finding is in the review's body")
	assert.Nil(t, initialized.Capabilities.Actions)

	read, err := calling.ReadChange(ctx)
	require.NoError(t, err)
	assert.Equal(t, change, read.Change)
	assert.Equal(t, "Round every amount.", read.Description)
	assert.NotNil(t, read.Issues, "a declared read with nothing in it arrives empty, never left out")
	assert.Empty(t, read.Issues)
	assert.NotNil(t, read.Discussion)
	assert.Len(t, read.Checks, 1)

	stands, err := calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: true, Now: &change}, stands)

	var posted string
	host.EXPECT().OwnReviews(mock.Anything, 42).Return(nil, nil).Once()
	host.EXPECT().Review(mock.Anything, 42, head, mock.Anything).RunAndReturn(func(_ context.Context, _ int, _ surfacev1.Revision, body string) error {
		posted = body
		return &surfacev1.CouldNotRead{Message: "connection reset", Retryable: true}
	}).Once()
	publish := surfacev1.PublishParams{Key: "k", Change: change, Review: review,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}}
	_, err = calling.Publish(ctx, publish)
	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.False(t, failed.Published)
	assert.True(t, surfacev1.Retryable(err), "the answer was lost, so Panel asks again")
	assert.Contains(t, posted, "**Problem.** Totals drift since \\#\u200b12\\.")
	assert.Contains(t, posted, "<summary>1 earlier finding closed</summary>", "laid out from 1.1")

	host.EXPECT().OwnReviews(mock.Anything, 42).Return([]string{posted}, nil).Once()
	published, err := calling.Publish(ctx, publish)
	require.NoError(t, err, "the review is found, never posted twice")
	assert.Empty(t, published.Threads)
}

func TestSession_AReadNotDeclaredNeverCrosses(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Twice()
	host.EXPECT().MergeBase(mock.Anything, "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().Discussion(mock.Anything, pr).Return(nil, nil).Once()
	calling := served(t, host)

	initialized, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	read, err := calling.ReadChange(ctx)
	require.NoError(t, err)

	assert.Nil(t, initialized.Capabilities.Reads.Issues)
	assert.Nil(t, initialized.Capabilities.Reads.Checks)
	assert.Nil(t, read.Issues, "not offered is left out")
	assert.Nil(t, read.Checks, "not offered is left out")
}

func TestSession_EachFailureCrossesAsTheProtocolsAnswer(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(github.PullRequest{}, &surfacev1.CouldNotRead{Message: "502", Retryable: true}).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(github.PullRequest{}, &surfacev1.NotPermitted{Message: "403"}).Once()
	calling := served(t, host)
	_, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)

	_, err = calling.ReadChange(ctx)
	assert.True(t, surfacev1.Retryable(err))

	_, err = calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	var refused *surfacev1.NotPermitted
	assert.ErrorAs(t, err, &refused)
}

func TestSession_ARepositoryWithoutTheAppDoesNotStart(t *testing.T) {
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{}, &surfacev1.NotThisAdapters{Message: "not installed"}).Once()
	calling := served(t, host)

	_, err := calling.Initialize(context.Background(), asked)

	var unknown *surfacev1.NotThisAdapters
	assert.ErrorAs(t, err, &unknown)
}

var review = surfacev1.Publication{
	Verdict:    surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked, Holds: []surfacev1.Outcome{surfacev1.OutcomeBlocked}},
	Risks:      []surfacev1.Risk{},
	Shortfalls: []surfacev1.Shortfall{},
	Findings: []surfacev1.Finding{{
		ID: "f1", Lens: "correctness", Severity: surfacev1.FindingSeverityBlocking, Anchor: anchor,
		Substance: surfacev1.Substance{Problem: "Totals drift since #12.", Impact: "Buyers overpay.", Remedy: "Round each amount."},
		Citations: []surfacev1.CodeRef{{Path: path, StartLine: 3, EndLine: 3}},
	}},
	Closed:          []surfacev1.ClosedFinding{{ID: "f0", Anchor: anchor, Problem: "Nothing tests rounding.", Cause: surfacev1.ClosedFindingCauseFixed}},
	Excluded:        []surfacev1.Exclusion{},
	RulesNotApplied: []surfacev1.RuleNotApplied{},
	Usage:           []surfacev1.PersonaUsage{},
}
