package adapter

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func onLines(path string, start, end int) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end}
}

func publishing(summary string) surfacev1.PublishParams {
	return surfacev1.PublishParams{Key: "k1", Change: change, Review: surfacev1.Publication{
		Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked}, Summary: summary,
		Findings: []surfacev1.Finding{
			{ID: "f1", Severity: surfacev1.FindingSeverityBlocking, Anchor: onLines("orders.py", 4, 6),
				Substance: surfacev1.Substance{Problem: "Totals drift", Impact: "Buyers overpay", Remedy: "Round once"}},
			{ID: "f2", Severity: surfacev1.FindingSeverityAdvisory, Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindChange},
				Substance: surfacev1.Substance{Problem: "No test covers it", Impact: "It can come back", Remedy: "Add one"}},
		},
	}}
}

func TestPublish_IsOneCommentThatTellsEveryFinding(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().CommentsBy(ctx, "7", 42, panel).Return([]string{"An earlier review." + markerOf("k0")}, nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var body string
	host.EXPECT().Comment(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, posted string) error {
		body = posted
		return nil
	}).Once()

	got, err := a.Publish(ctx, publishing("/close"))

	require.NoError(t, err)
	assert.Equal(t, surfacev1.PublishResult{Threads: []surfacev1.Placement{}}, got)
	assert.True(t, strings.HasPrefix(body, "# Blocked\n"), body)
	assert.True(t, strings.HasSuffix(body, "\n\n"+markerOf("k1")), body)
	for _, told := range []string{"Totals drift", "Buyers overpay", "Round once", "No test covers it", "It can come back", "Add one"} {
		assert.Contains(t, body, told)
	}
	assert.Contains(t, body, "[`orders.py:4–6`]("+mr.Web+"/-/blob/"+string(head)+"/orders.py#L4-6)")
	assert.Contains(t, body, "("+mr.Web+"/-/commit/"+string(head)+")")
	assert.NotRegexp(t, `(?m)^\s*/`, body, "GitLab runs a line that starts with a slash")
}

func TestPublish_ARetryFindsTheReviewAndPostsNoSecondOne(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().CommentsBy(ctx, "7", 42, panel).Return([]string{"# Blocked\n\n" + markerOf("k1")}, nil).Once()

	got, err := a.Publish(ctx, publishing("Fine."))

	require.NoError(t, err)
	assert.NotNil(t, got.Threads)
}

func TestPublish_AReviewOfAnotherHeadOrProjectIsNotPosted(t *testing.T) {
	a, host := initialized(t)
	pushed := mr
	pushed.Head = moved
	host.EXPECT().CommentsBy(ctx, "7", 42, panel).Return(nil, nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(pushed, nil).Once()
	elsewhere := publishing("Fine.")
	elsewhere.Change.Repository = "acme/ledger"

	for _, params := range []surfacev1.PublishParams{publishing("Fine."), elsewhere} {
		_, err := a.Publish(ctx, params)

		var failed *surfacev1.CouldNotPublish
		require.ErrorAs(t, err, &failed)
		assert.False(t, failed.Published)
		assert.False(t, failed.Retryable)
	}
}

func TestPublish_AFailureSaysNothingIsVisibleAndWhetherToTryAgain(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "down", Retryable: true}
	for name, failing := range map[string]func(*MockHost){
		"reading the comments": func(host *MockHost) {
			host.EXPECT().CommentsBy(ctx, "7", 42, panel).Return(nil, down).Once()
		},
		"checking the head": func(host *MockHost) {
			host.EXPECT().CommentsBy(ctx, "7", 42, panel).Return(nil, nil).Once()
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, down).Once()
		},
		"posting": func(host *MockHost) {
			host.EXPECT().CommentsBy(ctx, "7", 42, panel).Return(nil, nil).Once()
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			host.EXPECT().Comment(ctx, "7", 42, mock.Anything).Return(down).Once()
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			failing(host)

			_, err := a.Publish(ctx, publishing("Fine."))

			assert.Equal(t, &surfacev1.CouldNotPublish{Message: "down", Retryable: true}, err)
		})
	}
}

func TestBodyOf_AReviewOverGitLabsLimitIsRefusedNeverCut(t *testing.T) {
	empty, err := bodyOf(publishing("é"), mr.Web, "<!-- m -->")
	require.NoError(t, err)
	room := maxBody - utf8.RuneCountInString(empty)

	_, err = bodyOf(publishing(strings.Repeat("é", room+1)), mr.Web, "<!-- m -->")
	assert.NoError(t, err)

	_, err = bodyOf(publishing(strings.Repeat("é", room+2)), mr.Web, "<!-- m -->")
	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "the review is 1000001 characters long, and GitLab takes at most 1000000 in one comment"}, err)
}

func TestLinkTo_APathStaysInsideItsLink(t *testing.T) {
	assert.Equal(t, "w/-/blob/h/a%20%28b%29%3F/%5Bc%5D.py#L5", linkTo("w", "h", onLines("a (b)?/[c].py", 5, 5)))
	assert.Equal(t, "w/-/blob/h/README.md?plain=1#L5-7", linkTo("w", "h", onLines("README.md", 5, 7)))
	assert.Empty(t, linkTo("w", "h", surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}))
}
