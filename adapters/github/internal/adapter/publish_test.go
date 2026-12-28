package adapter

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func publishing(summary string) surfacev1.PublishParams {
	return surfacev1.PublishParams{Key: "k1", Change: change, Review: surfacev1.Publication{
		Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeApprovableClean}, Summary: summary,
	}}
}

func TestMarkerOf_IsOneHiddenCommentPerKeyWhateverTheKeyHolds(t *testing.T) {
	assert.Regexp(t, `^<!-- panel:review:[0-9a-f]{64} -->$`, markerOf("--> @ada"))
	assert.Equal(t, markerOf("k1"), markerOf("k1"))
	assert.NotEqual(t, markerOf("k1"), markerOf("k2"))
}

func TestBodyOf_IsTheReviewEscapedForGitHubThenTheMarker(t *testing.T) {
	body, err := bodyOf(publishing("Ask @ada.").Review, layout.Host{}, "<!-- m -->")

	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(body, "# Approvable\n\nAsk @\u200bada"), body)
	assert.True(t, strings.HasSuffix(body, "\n\n<!-- m -->"), body)
}

// A retry finds the review by its marker, and an opened comment would hide
// what follows it, so no text of the review's starts or ends one.
func TestBodyOf_TheMarkerIsTheOnlyHiddenComment(t *testing.T) {
	hiding, path := "--> <!-- hidden `--> <!-- in code`", "orders.py"
	block := hiding + "\n" + hiding
	review := publishing(hiding).Review
	review.Findings = []surfacev1.Finding{{
		Severity: surfacev1.FindingSeverityBlocking, Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path},
		Substance: surfacev1.Substance{Problem: hiding, Impact: hiding, Remedy: hiding, Proposal: &block},
	}}

	body, err := bodyOf(review, layout.Host{}, "<!-- m -->")

	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(body, "```\n"+block+"\n```"), "a block is code, where nothing is a comment")
	outside := strings.Replace(body, "```\n"+block+"\n```", "", 1)
	assert.Equal(t, 1, strings.Count(outside, "<!--"), body)
	assert.Equal(t, 1, strings.Count(outside, "-->"), body)
}

func TestBodyOf_AReviewOverGitHubsLimitIsRefusedSayingWhy(t *testing.T) {
	empty, err := bodyOf(publishing("é").Review, layout.Host{}, "<!-- m -->")
	require.NoError(t, err)
	room := 65_536 - utf8.RuneCountInString(empty)

	_, err = bodyOf(publishing(strings.Repeat("é", room+1)).Review, layout.Host{}, "<!-- m -->")
	assert.NoError(t, err, "characters are counted, not bytes")

	_, err = bodyOf(publishing(strings.Repeat("é", room+2)).Review, layout.Host{}, "<!-- m -->")
	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "the review is 65537 characters long, and GitHub takes at most 65536 in one post"}, err)
}

func finding(id string, anchor surfacev1.Anchor) surfacev1.Finding {
	return surfacev1.Finding{ID: id, Severity: surfacev1.FindingSeverityBlocking, Anchor: anchor,
		Substance: surfacev1.Substance{Problem: id + " drifts", Impact: "Buyers overpay", Remedy: "Round once"}}
}

var (
	orders   = "orders.py"
	diff     = map[string][]github.Lines{orders: {{Start: 1, End: 9}}}
	drifting = func() surfacev1.PublishParams {
		params := publishing("Fine.")
		whole := finding("whole", surfacev1.Anchor{Kind: surfacev1.AnchorKindChange})
		whole.Severity = surfacev1.FindingSeverityAdvisory
		params.Review.Findings = []surfacev1.Finding{
			finding("shown", onLines(orders, 4, 6)), finding("far", onLines(orders, 80, 81)),
			finding("elsewhere", onLines("ledger.py", 2, 3)), whole,
		}
		return params
	}
)

func TestPublish_AFindingSitsOnItsLinesAndWhatCannotStaysInTheReview(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 6, Body: "An earlier review." + markerOf("k0")}}, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, 42).Return(diff, nil).Once()
	var body string
	var comments []github.LineComment
	host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ int, _ surfacev1.Revision, _ github.ReviewEvent, posted string, on []github.LineComment) (int64, error) {
			body, comments = posted, on
			return 7, nil
		}).Once()
	host.EXPECT().OwnThreads(ctx, 42).RunAndReturn(func(context.Context, int) ([]github.Thread, error) {
		return []github.Thread{{ID: "T1", Body: comments[0].Body}, {ID: "T2", Body: comments[1].Body}, {ID: "T3", Body: comments[2].Body}}, nil
	}).Once()

	got, err := a.Publish(ctx, drifting())

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "shown", Thread: "T1"}, {Finding: "far", Thread: "T2"}, {Finding: "elsewhere", Thread: "T3"}}, got.Threads)
	require.Len(t, comments, 3)
	assert.Equal(t, github.Lines{Start: 4, End: 6}, comments[0].Lines)
	assert.True(t, strings.HasPrefix(comments[0].Body, "**Blocking**\n\n**Problem.** shown drifts"), comments[0].Body)
	assert.Equal(t, github.Lines{Start: 9, End: 9}, comments[1].Lines)
	assert.Contains(t, comments[1].Body, "https://github.com/acme/shop/blob/"+string(head)+"/orders.py#L80-L81\n\n**Blocking**")
	assert.True(t, strings.HasSuffix(comments[1].Body, "\n\n"+layout.ThreadMarker("far")), comments[1].Body)
	assert.Equal(t, orders, comments[2].Path, "a blocking finding outside the diff still gets a thread")
	assert.Equal(t, github.Lines{Start: 1, End: 1}, comments[2].Lines)
	assert.Contains(t, comments[2].Body, "**About** `ledger.py:2–3`")
	assert.Contains(t, body, "(https://github.com/acme/shop/commit/"+string(head)+")")
	// Nothing is silently lost: each finding is told whole, in one place.
	assert.Contains(t, body, "**Problem.** whole drifts")
	for _, id := range []string{"shown", "far", "elsewhere"} {
		assert.NotContains(t, body, "**Problem.** "+id+" drifts")
		assert.Contains(t, body, id+" drifts", "the review still names what blocks")
	}
}

func TestCommentOn_AMergedFindingsThreadLinksToTheOtherPlacesItWasRaisedOn(t *testing.T) {
	merged := finding("shown", onLines(orders, 4, 6))
	merged.MergedFrom = []surfacev1.Origin{{ID: "shown", Anchor: merged.Anchor}, {ID: "other", Anchor: onLines("ledger.py", 2, 3)}}
	link := func(anchor surfacev1.Anchor, at surfacev1.Revision) string {
		return linkTo("https://github.com/acme/shop", at, anchor)
	}

	comment := commentOn(merged, nil, spot{path: orders, lines: github.Lines{Start: 4, End: 6}}, layout.Host{LinkTo: link, Reviewed: "9f2c"})

	assert.True(t, strings.HasSuffix(comment.Body, "\n\n**Also raised on** [`ledger.py:2–3`](https://github.com/acme/shop/blob/9f2c/ledger.py#L2-L3).\n\n"+layout.ThreadMarker("shown")), comment.Body)
}

func TestPublish_AFindingWithAThreadGetsNoSecondOneAndTheReviewLinksToIt(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 6, Body: "An earlier review." + markerOf("k0")}}, nil).Once()
	open := []github.Thread{
		{ID: "T1", URL: "https://github.com/acme/shop/pull/42#discussion_r1", Body: "Drifts.\n\n" + layout.ThreadMarker("shown")},
		{ID: "T2", URL: "https://github.com/acme/shop/pull/42#discussion_r2", Body: "Drifts.\n\n" + layout.ThreadMarker("shown")},
		{ID: "T3", URL: "https://github.com/acme/shop/pull/42#discussion_r3", Body: "Closed.\n\n" + layout.ThreadMarker("gone")},
		{ID: "T4", URL: "https://github.com/acme/shop/pull/42#discussion_r4", Body: "No marker."},
	}
	host.EXPECT().OwnThreads(ctx, 42).Return(open, nil).Twice()
	host.EXPECT().Diff(ctx, 42).Return(diff, nil).Once()
	var body string
	// The still-open finding keeps its link when GitHub refuses the new line.
	host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.Anything, mock.MatchedBy(func(on []github.LineComment) bool {
		return len(on) == 2 && strings.HasSuffix(on[0].Body, layout.ThreadMarker("far"))
	})).Return(0, &github.Refused{Failure: errors.New("422")}).Once()
	host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.Anything, []github.LineComment(nil)).RunAndReturn(
		func(_ context.Context, _ int, _ surfacev1.Revision, _ github.ReviewEvent, posted string, _ []github.LineComment) (int64, error) {
			body = posted
			return 7, nil
		}).Once()

	params, gone := drifting(), "gone"
	params.Review.Closed = []surfacev1.ClosedFinding{{ID: gone, Anchor: onLines("ledger.py", 2, 3), Problem: "gone drifts", Cause: surfacev1.ClosedFindingCauseResolvedByPerson, At: &params.Change.Head}}
	params.Review.Risks = []surfacev1.Risk{{Source: surfacev1.RiskSourceRules, Reason: "a person approves the change", Finding: &gone}}

	got, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "shown", Thread: "T1"}}, got.Threads)
	assert.Contains(t, body, "still open · [`orders.py:4–6`](https://github.com/acme/shop/pull/42#discussion_r1): shown drifts")
	assert.NotContains(t, body, "**Problem.** shown drifts")
	assert.Contains(t, body, "**Problem.** far drifts")
	assert.Contains(t, body, "Closed at `9f2c000`: 1 resolved by a person ([`ledger.py:2–3`](https://github.com/acme/shop/pull/42#discussion_r3)). More on its thread.")
	assert.Contains(t, body, "a person approves the change ([its thread](https://github.com/acme/shop/pull/42#discussion_r3))")
	assert.NotContains(t, body, "gone drifts")
	assert.NotContains(t, body, "discussion_r4")
}

func TestPublish_ARiskTheScoutRaisedGetsOneThread(t *testing.T) {
	earlier, fresh := "r1", "r2"
	lines, removed := onLines(orders, 4, 6), onFile("ledger.py")
	params := publishing("Fine.")
	params.Review.Risks = []surfacev1.Risk{
		{ID: &earlier, Anchor: &lines, Source: surfacev1.RiskSourceScout, Reason: "Lets staff refund"},
		{ID: &fresh, Anchor: &removed, Source: surfacev1.RiskSourceScout, Reason: "Drops totals"},
		{Source: surfacev1.RiskSourceRules, Reason: "a person approves the change"},
	}
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{{ID: "T1", URL: "https://github.com/acme/shop/pull/42#discussion_r1", Body: "Risk\n\n" + layout.RiskMarker(earlier)}}, nil).Twice()
	host.EXPECT().Diff(ctx, 42).Return(diff, nil).Once()
	host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.MatchedBy(func(body string) bool {
		return strings.Contains(body, "- Lets staff refund ([its thread](https://github.com/acme/shop/pull/42#discussion_r1))") && strings.Contains(body, "- Drops totals ")
	}), []github.LineComment{{Path: orders, Lines: github.Lines{Start: 1, End: 1},
		Body: "**About** `ledger.py`, which has no line in this diff to comment on.\n\n**Risk for a person to weigh**\n\nDrops totals\n\n" + layout.RiskMarker(fresh)}}).Return(7, nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_ALineGitHubRefusesCostsItsPlaceAndNothingElse(t *testing.T) {
	a, host := initialized(t, github.Access{})
	a.cannotWithdraw = true
	host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, 42).Return(diff, nil).Once()
	host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.Anything, mock.MatchedBy(func(on []github.LineComment) bool { return len(on) == 3 })).Return(0, &github.Refused{Failure: errors.New("422")}).Once()
	host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.MatchedBy(func(body string) bool {
		return strings.Count(body, "**Problem.**") == 4 && strings.Contains(body, cannotRequest)
	}), []github.LineComment(nil)).Return(7, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Once()

	params := drifting()
	params.Review.Verdict.Outcome = surfacev1.OutcomeBlocked

	got, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Empty(t, got.Threads)
}

// The review is out, so nothing after it says that it is not.
func TestPublish_ThreadsThatCannotBeNamedLeaveTheReviewPublished(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, 42).Return(diff, nil).Once()
	host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.Anything, mock.Anything).Return(7, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, &surfacev1.CouldNotRead{Message: "502", Retryable: true}).Once()

	got, err := a.Publish(ctx, drifting())

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{}, got.Threads)
}

func TestPublish_AReviewAlreadyOutUnderItsKeyIsNotPublishedAgain(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Body: "# Approvable\r\n\r\n" + markerOf("k1")}}, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{{ID: "T1", Body: "Drifts.\r\n\r\n" + layout.ThreadMarker("shown")}}, nil).Once()

	got, err := a.Publish(ctx, drifting())

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "shown", Thread: "T1"}}, got.Threads)
}

func TestPublish_AnotherRepositorysReviewReachesNoHost(t *testing.T) {
	elsewhere := publishing("Fine.")
	elsewhere.Change.Repository = "acme/ledger"
	a, _ := initialized(t, github.Access{})

	_, err := a.Publish(ctx, elsewhere)

	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.False(t, failed.Published)
	assert.False(t, failed.Retryable)
}

func TestPublish_AReviewOverTheLimitIsNotPosted(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, 42).Return(nil, nil).Once()

	_, err := a.Publish(ctx, publishing(strings.Repeat("x", 70_000)))

	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.False(t, failed.Published)
}

// Whichever request failed, nothing is known to be visible, so Panel may try
// again wherever GitHub's failure says that it may help.
func TestPublish_AFailureSaysNothingIsPublishedAndWhetherToTryAgain(t *testing.T) {
	refused := &surfacev1.NotPermitted{Message: "403"}
	for name, tc := range map[string]struct{ failure, want error }{
		"GitHub down, or its answer lost":        {&surfacev1.CouldNotRead{Message: "502", Retryable: true}, &surfacev1.CouldNotPublish{Message: "502", Retryable: true}},
		"a commit no longer in the pull request": {&github.Refused{Failure: &surfacev1.CouldNotRead{Message: "422"}}, &surfacev1.CouldNotPublish{Message: "422"}},
		"a pull request gone":                    {&surfacev1.NotThisAdapters{Message: "404"}, &surfacev1.CouldNotPublish{Message: "404"}},
		"not permitted":                          {refused, refused},
		"anything else":                          {errors.New("odd"), &surfacev1.CouldNotPublish{Message: "odd"}},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t, github.Access{})
			host.EXPECT().OwnReviews(ctx, 42).Return(nil, tc.failure).Once()
			_, err := a.Publish(ctx, publishing("Fine."))
			assert.Equal(t, tc.want, err, "looking for the review")

			host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Times(3)
			host.EXPECT().OwnThreads(ctx, 42).Return(nil, tc.failure).Once()
			_, err = a.Publish(ctx, publishing("Fine."))
			assert.Equal(t, tc.want, err, "reading Panel's threads")

			host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Twice()
			host.EXPECT().Diff(ctx, 42).Return(nil, tc.failure).Once()
			_, err = a.Publish(ctx, publishing("Fine."))
			assert.Equal(t, tc.want, err, "reading the diff")

			host.EXPECT().Diff(ctx, 42).Return(nil, nil).Once()
			host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.Anything, mock.Anything).Return(0, tc.failure).Once()
			_, err = a.Publish(ctx, publishing("Fine."))
			assert.Equal(t, tc.want, err, "posting it")
		})
	}
}
