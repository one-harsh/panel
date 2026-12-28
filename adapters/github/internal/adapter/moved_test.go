package adapter

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func movedFinding(id string) surfacev1.Finding {
	path, start, end, earlier, at := "app/tax.py", 2, 3, "app/orders.py", head
	return surfacev1.Finding{ID: id, Severity: surfacev1.FindingSeverityBlocking, PlacedAt: &at,
		Anchor:    surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end},
		MovedFrom: &surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &earlier}, Substance: surfacev1.Substance{Problem: "Drifts."}}
}

func TestPublish_AMovedFindingsThreadStaysAndIsToldOnceWhereItsCodeWent(t *testing.T) {
	a, host := initialized(t, github.Access{Resolve: true})
	posting(host)
	params := publishing("Fine.")
	stayed := movedFinding("stayed")
	stayed.MovedFrom = nil
	params.Review.Findings = []surfacev1.Finding{movedFinding("moved"), movedFinding("told"), movedFinding("unthreaded"), stayed}
	movedThread := threadOf(1, "moved")
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{
		movedThread, threadOf(2, "told", "Moved.\n\n"+layout.MovedMarker(head)), threadOf(3, "stayed"),
	}, nil).Twice()
	host.EXPECT().Reply(ctx, 42, movedThread, "This finding's code moved: it is now at "+
		"[`app/tax.py:2–3`](https://github.com/acme/shop/blob/"+string(head)+"/app/tax.py#L2-L3).\n\n"+layout.MovedMarker(head)).Return(nil).Once()

	result, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Len(t, result.Threads, 3, "no thread is opened for the new place")
}

func TestPublish_AMoveThatCouldNotBeToldIsOutAndRetried(t *testing.T) {
	a, host := initialized(t, github.Access{})
	posting(host)
	params := publishing("Fine.")
	params.Review.Findings = []surfacev1.Finding{movedFinding("moved")}
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{threadOf(1, "moved")}, nil).Twice()
	host.EXPECT().Reply(ctx, 42, threadOf(1, "moved"), mock.Anything).Return(&surfacev1.CouldNotRead{Retryable: true, Message: "rate limited"}).Once()

	_, err := a.Publish(ctx, params)

	var notPublished *surfacev1.CouldNotPublish
	require.True(t, errors.As(err, &notPublished))
	assert.True(t, notPublished.Published)
	assert.True(t, notPublished.Retryable)
}

func TestPublish_AMovedFindingItsAuthorResolvedGetsOneReplyThatReopensAndTellsWhere(t *testing.T) {
	a, host := initialized(t, github.Access{Resolve: true})
	posting(host)
	params := publishing("Fine.")
	moved := movedFinding("moved")
	yes, reason := true, "Y is unchecked."
	moved.Reopen, moved.Reason = &yes, &reason
	params.Review.Findings = []surfacev1.Finding{moved}
	thread := threadOf(1, "moved", "**Fixed**.\n\n"+closedMarker)
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{thread}, nil).Twice()
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	reopened := host.EXPECT().Unresolve(ctx, pr, thread).Return(true, nil).Once()
	host.EXPECT().Reply(ctx, 42, thread, "**Reopened** at `9f2c000`: this still holds. Y is unchecked\\.\n\n"+
		"This finding's code moved: it is now at [`app/tax.py:2–3`](https://github.com/acme/shop/blob/"+string(head)+"/app/tax.py#L2-L3).\n\n"+
		reopenedMarker(head)+"\n"+layout.MovedMarker(head)).Return(nil).Once().NotBefore(reopened)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err, "and no second reply tells the move")
}

func TestPublish_AThreadThisReviewOpenedIsNotToldItsFindingMoved(t *testing.T) {
	a, host := initialized(t, github.Access{Resolve: true})
	review := posting(host)
	params := publishing("Fine.")
	params.Review.Findings = []surfacev1.Finding{movedFinding("moved")}
	opened := threadOf(1, "moved")
	opened.Review = 7
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{opened}, nil).Once().NotBefore(review)

	result, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "moved", Thread: "PRRC"}}, result.Threads)
}
