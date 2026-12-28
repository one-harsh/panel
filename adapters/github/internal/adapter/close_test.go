package adapter

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func threadOf(comment int64, finding string, replies ...string) github.Thread {
	return github.Thread{ID: "PRRC", Comment: comment, Body: "Drifts.\n\n" + layout.ThreadMarker(finding), Replies: replies}
}

func closing() surfacev1.PublishParams {
	at, reason := head, "It rounds once, see #12."
	closed := func(id string, cause surfacev1.ClosedFindingCause) surfacev1.ClosedFinding {
		return surfacev1.ClosedFinding{ID: id, Cause: cause, Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}, Problem: "Drifts.", At: &at, Reason: &reason}
	}
	params := publishing("Fine.")
	params.Review.Closed = []surfacev1.ClosedFinding{
		closed("fixed", surfacev1.ClosedFindingCauseFixed), closed("told", surfacev1.ClosedFindingCauseFixed),
		closed("unthreaded", surfacev1.ClosedFindingCauseFixed), closed("resolved", surfacev1.ClosedFindingCauseResolvedByPerson),
	}
	return params
}

var (
	fixed = threadOf(1, "fixed", "An answer to a question.")
	own   = []github.Thread{fixed, threadOf(2, "told", "**Fixed**.\r\n\r\n"+closedMarker), threadOf(3, "resolved")}
)

func TestPublish_AFixedFindingsThreadIsClosedAndThenToldOnce(t *testing.T) {
	for name, access := range map[string]github.Access{"resolved where the App may": {Resolve: true}, "collapsed where it may not": {}} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t, access)
			posting(host)
			host.EXPECT().OwnThreads(ctx, 42).Return(own, nil).Twice()
			var closed *mock.Call
			if access.Resolve {
				closed = host.EXPECT().Resolve(ctx, 42, fixed).Return(nil).Once()
			} else {
				closed = host.EXPECT().Collapse(ctx, fixed).Return(nil).Once()
			}
			host.EXPECT().Reply(ctx, 42, fixed, "**Fixed** at `9f2c000`. It rounds once, see \\#\u200b12\\.\n\n"+closedMarker).Return(nil).Once().NotBefore(closed)

			_, err := a.Publish(ctx, closing())

			require.NoError(t, err)
		})
	}
}

func TestPublish_AWithdrawnFindingsThreadIsClosedAndToldWhy(t *testing.T) {
	a, host := initialized(t, github.Access{Resolve: true})
	posting(host)
	at, reason := head, "The caller rounds."
	params := publishing("Fine.")
	params.Review.Closed = []surfacev1.ClosedFinding{{ID: "fixed", Cause: surfacev1.ClosedFindingCauseWithdrawn, Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}, Problem: "Drifts.", At: &at, Reason: &reason}}
	host.EXPECT().OwnThreads(ctx, 42).Return(own, nil).Twice()
	host.EXPECT().Resolve(ctx, 42, fixed).Return(nil).Once()
	host.EXPECT().Reply(ctx, 42, fixed, "**Withdrawn** at `9f2c000`. The caller rounds\\.\n\n"+closedMarker).Return(nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_AnAcceptedFindingsThreadIsToldOnceAndStaysOpen(t *testing.T) {
	by, disagrees := "ann", false
	params := closing()
	params.Review.Closed = params.Review.Closed[:1]
	params.Review.Closed[0].Cause, params.Review.Closed[0].By, params.Review.Closed[0].Concurs = surfacev1.ClosedFindingCauseAccepted, &by, &disagrees
	a, host := initialized(t, github.Access{Resolve: true})
	posting(host)
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{fixed}, nil).Twice()
	var told string
	host.EXPECT().Reply(ctx, 42, fixed, mock.Anything).RunAndReturn(func(_ context.Context, _ int, _ github.Thread, body string) error {
		told = body
		return nil
	}).Once()

	_, err := a.Publish(ctx, params)
	require.NoError(t, err)
	assert.Equal(t, "**Accepted** at `9f2c000` by ann. Panel does not agree it is harmless. It rounds once, see \\#\u200b12\\.\n\n"+closedMarker, told)

	posting(host)
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{threadOf(1, "fixed", told)}, nil).Twice()
	_, err = a.Publish(ctx, params)
	require.NoError(t, err)
}

func TestPublish_AClosedRisksThreadIsResolvedAndToldWhyOnce(t *testing.T) {
	a, host := initialized(t, github.Access{Resolve: true})
	posting(host)
	thread, told := github.Thread{ID: "T1", Body: "Risk\n\n" + layout.RiskMarker("r1")}, github.Thread{ID: "T2", Body: "Risk\n\n" + layout.RiskMarker("r2"), Replies: []string{closedMarker}}
	params := publishing("Fine.")
	for _, id := range []string{"r1", "r2", "unthreaded"} {
		params.Review.ClosedRisks = append(params.Review.ClosedRisks, surfacev1.ClosedRisk{ID: id, Anchor: onFile(orders), Risk: "Drops totals", Cause: surfacev1.ClosedRiskCauseNoLongerStands, At: head})
	}
	params.Review.ClosedRisks = append(params.Review.ClosedRisks, surfacev1.ClosedRisk{ID: "r3", Anchor: onFile(orders), Risk: "Drops totals", Cause: surfacev1.ClosedRiskCauseResolvedByPerson, At: head})
	resolvedByPerson := github.Thread{ID: "T3", Body: "Risk\n\n" + layout.RiskMarker("r3")}
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{thread, told, resolvedByPerson}, nil).Twice()
	resolved := host.EXPECT().Resolve(ctx, 42, thread).Return(nil).Once()
	host.EXPECT().Reply(ctx, 42, thread, "**No longer a risk** at `9f2c000`: it is no longer raised as a risk.\n\n"+closedMarker).Return(nil).Once().NotBefore(resolved)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_WhatRemainsOfAWithdrawnFindingIsToldOnItsThreadAndLinkedFromTheReview(t *testing.T) {
	a, host := initialized(t, github.Access{Resolve: true})
	withdrawn := fixed
	withdrawn.URL = "https://github.com/acme/shop/pull/42#discussion_r1"
	at, reason := head, "The caller rounds."
	params := publishing("Fine.")
	params.Review.Closed = []surfacev1.ClosedFinding{{ID: "fixed", Cause: surfacev1.ClosedFindingCauseWithdrawn, Anchor: onLines(orders, 4, 6), Problem: "Drifts.", At: &at, Reason: &reason}}
	left := finding("left", onLines(orders, 8, 8))
	left.Severity, left.RemainsOf = surfacev1.FindingSeverityAdvisory, &params.Review.Closed[0].ID
	params.Review.Findings = []surfacev1.Finding{left}
	host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, 42).Return(diff, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{withdrawn}, nil).Twice()
	var body string
	host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.Anything, []github.LineComment(nil)).RunAndReturn(
		func(_ context.Context, _ int, _ surfacev1.Revision, _ github.ReviewEvent, posted string, _ []github.LineComment) (int64, error) {
			body = posted
			return 7, nil
		}).Once()
	host.EXPECT().Resolve(ctx, 42, withdrawn).Return(nil).Once()
	host.EXPECT().Reply(ctx, 42, withdrawn, "**Withdrawn** at `9f2c000`. The caller rounds\\.\n\n**What remains, as an advisory:** left drifts\n\n"+closedMarker).Return(nil).Once()

	got, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Empty(t, got.Threads)
	assert.Contains(t, body, "1 advisory, set out below.")
	assert.Contains(t, body, "**Problem.** left drifts")
	assert.Contains(t, body, "*What remains of a withdrawn finding on* [`orders.py:4–6`]("+withdrawn.URL+")\n")
}

// The review is out by then, so Panel tries again for the reply alone.
func TestPublish_AFixedFindingThatCannotBeToldSaysTheReviewIsOut(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "502", Retryable: true}
	want := &surfacev1.CouldNotPublish{Message: "closing a thread: 502", Published: true, Retryable: true}
	published := []github.Review{{ID: 7, Body: markerOf("k1")}}
	for name, failing := range map[string]func(*MockHost){
		"its threads not read": func(host *MockHost) { host.EXPECT().OwnThreads(ctx, 42).Return(nil, down).Once() },
		"not collapsed": func(host *MockHost) {
			host.EXPECT().OwnThreads(ctx, 42).Return(own, nil).Once()
			host.EXPECT().Collapse(ctx, fixed).Return(down).Once()
		},
		"not replied to": func(host *MockHost) {
			host.EXPECT().OwnThreads(ctx, 42).Return(own, nil).Once()
			host.EXPECT().Collapse(ctx, fixed).Return(nil).Once()
			host.EXPECT().Reply(ctx, 42, fixed, mock.Anything).Return(down).Once()
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t, github.Access{})
			host.EXPECT().OwnReviews(ctx, 42).Return(published, nil).Once()
			failing(host)

			_, err := a.Publish(ctx, closing())

			assert.Equal(t, want, err)
		})
	}
}

func TestPublish_AThreadThatCannotBeClosedDoesNotStopTheNext(t *testing.T) {
	a, host := initialized(t, github.Access{})
	next := threadOf(2, "told")
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Body: markerOf("k1")}}, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{fixed, next}, nil).Once()
	host.EXPECT().Collapse(ctx, fixed).Return(&surfacev1.NotPermitted{Message: "403"}).Once()
	host.EXPECT().Collapse(ctx, next).Return(nil).Once()
	host.EXPECT().Reply(ctx, 42, next, mock.Anything).Return(&surfacev1.CouldNotRead{Message: "502", Retryable: true}).Once()

	_, err := a.Publish(ctx, closing())

	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "closing a thread: 403; 502", Published: true, Retryable: true}, err,
		"trying again can still help the second")
}

func TestNotClosed_AnyFailureSaysTheReviewIsOut(t *testing.T) {
	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "closing a thread: odd", Published: true}, notClosed(errors.New("odd")))
}
