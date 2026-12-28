package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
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

	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "reopening a finding's thread: 502", Published: true, Retryable: true}, err)
}
