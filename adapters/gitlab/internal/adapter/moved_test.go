package adapter

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func movedFinding(id string) surfacev1.Finding {
	moved, earlier, at := finding(id, blocking, onLines("tax.py", 2, 3)), onLines("orders.py", 4, 6), head
	moved.MovedFrom, moved.PlacedAt = &earlier, &at
	return moved
}

func TestPublish_AMovedFindingsThreadStaysAndGetsOneReplyThatLeavesItAsItWas(t *testing.T) {
	a, host := initialized(t)
	params := publishing("Fine.", movedFinding("moved"), movedFinding("told"))
	threads := []gitlab.Discussion{opened("d1", "moved", true), opened("d2", "told", false, movedBy("k0", "told"))}
	discussing(host, threads...)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	body := "This finding's code moved: it is now at [`tax.py:2–3`](" + mr.Web + "/-/blob/" + string(head) + "/tax.py#L2-3).\n\n" +
		markerOf("k1") + "\n" + layout.MovedMarker(head) + "\n" + layout.ThreadMarker("moved")
	host.EXPECT().AddReply(ctx, "7", 42, "d1", body, true).RunAndReturn(func(_ context.Context, _ string, _ int, _, body string, _ bool) error {
		threads[0].Replies = append(threads[0].Replies, body)
		return nil
	}).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var summary string
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, body string) error {
		summary = body
		return nil
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return append(threads, gitlab.Discussion{Note: 400, Body: summary}), nil
	}).Once()

	result, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "moved", Thread: "d1"}, {Finding: "told", Thread: "d2"}}, result.Threads, "no thread is opened for the new place")
}

func TestUntold_AReplyOnAMoveIsNotOneOnTheFindingsClosing(t *testing.T) {
	moveTold := "Moved.\n\n" + markerOf("k0") + "\n" + layout.MovedMarker(head) + "\n" + layout.ThreadMarker("fixed")
	shown := visible{threads: map[string]gitlab.Discussion{"fixed": opened("d1", "fixed", false, moveTold)}}

	assert.Len(t, shown.untold([]surfacev1.ClosedFinding{closed("fixed", surfacev1.ClosedFindingCauseFixed)}), 1)
}

func movedAndReopened() surfacev1.PublishParams {
	yes, reason := true, "Nothing rounds it."
	both := movedFinding("resolved")
	both.Reopen, both.Reason = &yes, &reason
	return publishing("Fine.", both)
}

func reopenedAndMoved(key string) string {
	return "**Reopened**.\n\nMoved.\n\n" + reopenedMarker(head) + "\n" + markerOf(key) + "\n" + layout.MovedMarker(head) + "\n" + layout.ThreadMarker("resolved")
}

func TestPublish_AMovedFindingsThreadBeingReopenedGetsOneReplyThatSaysBoth(t *testing.T) {
	a, host := initialized(t)
	thread := resolvedBy(ann)
	discussing(host, thread)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	body := "**Reopened** at `9f2c000`: this still holds. Nothing rounds it\\.\n\n" +
		"This finding's code moved: it is now at [`tax.py:2–3`](" + mr.Web + "/-/blob/" + string(head) + "/tax.py#L2-3).\n\n" +
		reopenedMarker(head) + "\n" + markerOf("k1") + "\n" + layout.MovedMarker(head) + "\n" + layout.ThreadMarker("resolved")
	host.EXPECT().AddReply(ctx, "7", 42, "d1", body, false).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var summary string
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, body string) error {
		summary = body
		return nil
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return []gitlab.Discussion{opened("d1", "resolved", false, body), {ID: "summary", Note: 400, Body: summary}}, nil
	}).Once()

	_, err := a.Publish(ctx, movedAndReopened())

	require.NoError(t, err)
}

func TestPublish_ARetryAfterTheReplyThatSaysBothPostsNothingNew(t *testing.T) {
	for name, resolved := range map[string]bool{"left open": false, "left resolved": true} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := movedAndReopened()
			thread := resolvedBy(ann, reopenedAndMoved("k1"))
			thread.Resolved = resolved
			discussing(host, thread, summaryFor(t, a, params, thread))
			if resolved {
				host.EXPECT().Unresolve(ctx, "7", 42, "d1").Return(nil).Once()
			}

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

func TestPublish_AThreadThisReviewOpenedIsNotToldItsFindingMoved(t *testing.T) {
	a, host := initialized(t)
	params := publishing("Fine.", movedFinding("moved"))
	thread := gitlab.Discussion{ID: "d1", Note: 301, Body: threadBy("k1", "moved")}
	discussing(host, thread, summaryFor(t, a, params, thread))

	result, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "moved", Thread: "d1"}}, result.Threads)
}

func movedBy(key, finding string) string {
	return "Moved.\n\n" + markerOf(key) + "\n" + layout.MovedMarker(head) + "\n" + layout.ThreadMarker(finding)
}

func TestPublish_AMoveReplyGitLabRefusesOrDropsIsAFailureWorthRetryingOnlyIfDropped(t *testing.T) {
	for name, tc := range map[string]struct {
		answer    error
		retryable bool
	}{"refused": {&surfacev1.CouldNotRead{Message: "400"}, false}, "dropped": {nil, true}} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := publishing("Fine.", movedFinding("moved"))
			thread := opened("d1", "moved", false)
			summary := summaryFor(t, a, params, thread)
			discussing(host, thread)
			host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
			host.EXPECT().AddReply(ctx, "7", 42, "d1", mock.Anything, false).Return(tc.answer).Once()
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			if tc.answer != nil {
				host.EXPECT().Comment(ctx, "7", 42, summary.Body).Return(nil).Once()
			} else {
				host.EXPECT().PublishDrafts(ctx, "7", 42, summary.Body).Return(nil).Once()
			}
			discussing(host, thread, summary)

			_, err := a.Publish(ctx, params)

			assert.Equal(t, &surfacev1.CouldNotPublish{Published: true, Retryable: tc.retryable,
				Message: "GitLab does not show Panel's reply on the threads of these moved findings: moved"}, err)
		})
	}
}

func TestPublish_ARetryPostsOnlyTheMoveReplyThatIsMissing(t *testing.T) {
	a, host := initialized(t)
	params := publishing("Fine.", movedFinding("moved"), movedFinding("told"))
	untold, told := opened("d1", "moved", true), opened("d2", "told", false, movedBy("k1", "told"))
	summary := summaryFor(t, a, params, untold, told)
	discussing(host, untold, told, summary)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().AddReply(ctx, "7", 42, "d1", mock.Anything, true).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, "").Return(nil).Once()
	discussing(host, opened("d1", "moved", true, movedBy("k1", "moved")), told, summary)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}
