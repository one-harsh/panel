package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Published already, so only what follows the review is done.
func reopening(t *testing.T, access github.Access, threads ...github.Thread) (*Adapter, *MockHost, surfacev1.PublishParams) {
	t.Helper()
	a, host := initialized(t, access)
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Body: markerOf("k1")}}, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(threads, nil).Once()
	yes, reason := true, "Nothing rounds it, see #12."
	params := publishing("Fine.")
	params.Review.Findings = []surfacev1.Finding{
		{ID: "resolved", Severity: surfacev1.FindingSeverityAdvisory, Reopen: &yes, Reason: &reason},
		{ID: "open", Severity: surfacev1.FindingSeverityAdvisory},
	}
	return a, host, params
}

var resolved = threadOf(1, "resolved", "**Fixed**.\n\n"+closedMarker, "**Reopened**.\n\n"+reopenedMarker("41ab"))

func TestPublish_AThreadItsAuthorResolvedIsReopenedThenTold(t *testing.T) {
	a, host, params := reopening(t, github.Access{Resolve: true}, resolved, threadOf(2, "open"))
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	reopened := host.EXPECT().Unresolve(ctx, pr, resolved).Return(true, nil).Once()
	host.EXPECT().Reply(ctx, 42, resolved, "**Reopened** at `9f2c000`: this still holds. Nothing rounds it, see \\#\u200b12\\.\n\n"+reopenedMarker(head)).
		Return(nil).Once().NotBefore(reopened)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err, "a thread told at an earlier head is told again")
}

func TestPublish_WithoutResolvingAThreadItsAuthorResolvedIsOnlyTold(t *testing.T) {
	a, host, params := reopening(t, github.Access{}, resolved)
	host.EXPECT().Reply(ctx, 42, resolved, "**Still holds** at `9f2c000`. Nothing rounds it, see \\#\u200b12\\.\n\n"+reopenedMarker(head)).Return(nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_ARetryTellsNoThreadTwice(t *testing.T) {
	told := threadOf(1, "resolved", "**Reopened**.\n\n"+reopenedMarker(head))
	a, _, params := reopening(t, github.Access{Resolve: true}, told)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_AThreadAnotherResolvedSinceIsLeftAsItIs(t *testing.T) {
	a, host, params := reopening(t, github.Access{Resolve: true}, resolved)
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().Unresolve(ctx, pr, resolved).Return(false, nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err, "and is not told")
}

// The review is out by then, so Panel tries again for what is missing.
func TestPublish_AThreadThatCannotBeReopenedSaysTheReviewIsOut(t *testing.T) {
	a, host, params := reopening(t, github.Access{Resolve: true}, resolved)
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().Unresolve(ctx, pr, resolved).Return(false, &surfacev1.CouldNotRead{Message: "502", Retryable: true}).Once()

	_, err := a.Publish(ctx, params)

	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "reopening a thread: 502", Published: true, Retryable: true}, err)
}

func reopeningRisk(t *testing.T, access github.Access, threads ...github.Thread) (*Adapter, *MockHost, surfacev1.PublishParams) {
	t.Helper()
	a, host, params := reopening(t, access, threads...)
	params.Review.Findings, params.Review.Risks = nil, reopenedRisks()
	return a, host, params
}

func reopenedRisks() []surfacev1.Risk {
	yes, id, why := true, "r1", "raised again on the code as it now is"
	return []surfacev1.Risk{
		{ID: &id, Source: surfacev1.RiskSourceScout, Reason: "Drops totals", Reopen: &yes, ReopenReason: &why},
		{Source: surfacev1.RiskSourceRules, Reason: "the change edits the rules"},
	}
}

var resolvedRisk = github.Thread{ID: "PRRC_9", Body: "Drops totals\n\n" + layout.RiskMarker("r1"), Replies: []string{"**Reopened**.\n\n" + reopenedMarker("41ab")}}

func TestPublish_ARisksThreadItsAuthorResolvedIsReopenedThenTold(t *testing.T) {
	a, host, params := reopeningRisk(t, github.Access{Resolve: true}, resolvedRisk)
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	reopened := host.EXPECT().Unresolve(ctx, pr, resolvedRisk).Return(true, nil).Once()
	host.EXPECT().Reply(ctx, 42, resolvedRisk, "**Reopened** at `9f2c000`: raised again on the code as it now is.\n\nDrops totals\n\n"+reopenedMarker(head)).
		Return(nil).Once().NotBefore(reopened)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_WithoutResolvingARisksThreadIsOnlyTold(t *testing.T) {
	a, host, params := reopeningRisk(t, github.Access{}, resolvedRisk)
	host.EXPECT().Reply(ctx, 42, resolvedRisk, "**Still holds** at `9f2c000`. Raised again on the code as it now is.\n\nDrops totals\n\n"+reopenedMarker(head)).Return(nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_ARisksThreadAPersonResolvedSinceIsLeftAsItIs(t *testing.T) {
	a, host, params := reopeningRisk(t, github.Access{Resolve: true}, resolvedRisk)
	params.Review.Risks[0].Answer = &surfacev1.RiskAnswer{To: "second", Reason: "Nothing shows it."}
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().Unresolve(ctx, pr, resolvedRisk).Return(false, nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err, "and is neither told nor answered")
}

func TestPublish_ARetryTellsNoRisksThreadTwice(t *testing.T) {
	told := github.Thread{ID: "PRRC_9", Body: resolvedRisk.Body, Replies: []string{"**Reopened**.\n\n" + reopenedMarker(head)}}
	a, _, params := reopeningRisk(t, github.Access{Resolve: true}, told)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_ARisksThreadsNotReadSayTheReviewIsOut(t *testing.T) {
	a, host := initialized(t, github.Access{Resolve: true})
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Body: markerOf("k1")}}, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, &surfacev1.CouldNotRead{Message: "502", Retryable: true}).Once()
	params := publishing("Fine.")
	params.Review.Risks = reopenedRisks()

	_, err := a.Publish(ctx, params)

	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "reopening a thread: 502", Published: true, Retryable: true}, err)
}
