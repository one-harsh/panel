package adapter

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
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
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return([]gitlab.Discussion{{Body: "An earlier review." + markerOf("k0")}}, nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var body string
	host.EXPECT().Comment(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, posted string) error {
		body = posted
		return nil
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return []gitlab.Discussion{{Body: body}}, nil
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
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return([]gitlab.Discussion{{Body: "# Blocked\n\n" + markerOf("k1")}}, nil).Once()

	got, err := a.Publish(ctx, publishing("Fine."))

	require.NoError(t, err)
	assert.NotNil(t, got.Threads)
}

func TestPublish_AReviewOfAnotherHeadOrProjectIsNotPosted(t *testing.T) {
	a, host := initialized(t)
	pushed := mr
	pushed.Head = moved
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return(nil, nil).Once()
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

func TestPublish_AFailureSaysWhetherAnythingIsVisibleAndWhetherToTryAgain(t *testing.T) {
	down, refused := &surfacev1.CouldNotRead{Message: "down", Retryable: true}, &surfacev1.CouldNotRead{Message: "422"}
	showing := func(host *MockHost, shown []gitlab.Discussion, err error) {
		host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return(shown, err).Once()
	}
	posting := func(host *MockHost, answer error) {
		showing(host, nil, nil)
		host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
		host.EXPECT().Comment(ctx, "7", 42, mock.Anything).Return(answer).Once()
	}
	for name, tc := range map[string]struct {
		failing func(*MockHost)
		want    error
	}{
		"reading what is there": {func(host *MockHost) {
			showing(host, nil, down)
		}, &surfacev1.CouldNotPublish{Message: "down", Retryable: true}},
		"checking the head": {func(host *MockHost) {
			showing(host, nil, nil)
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, down).Once()
		}, &surfacev1.CouldNotPublish{Message: "down", Retryable: true}},
		"posting": {func(host *MockHost) {
			posting(host, refused)
			showing(host, nil, nil)
		}, &surfacev1.CouldNotPublish{Message: "422"}},
		"posting, and then reading": {func(host *MockHost) {
			posting(host, down)
			showing(host, nil, refused)
		}, &surfacev1.CouldNotPublish{Message: "down", Retryable: true}},
		"posting, though the comment is there": {func(host *MockHost) {
			posting(host, down)
			showing(host, []gitlab.Discussion{{Body: markerOf("k1")}}, nil)
		}, nil},
		"showing the comment": {func(host *MockHost) {
			posting(host, nil)
			showing(host, nil, nil)
		}, &surfacev1.CouldNotPublish{Retryable: true, Message: "GitLab does not show the summary it was sent"}},
		"reading it back": {func(host *MockHost) {
			posting(host, nil)
			showing(host, nil, down)
		}, &surfacev1.CouldNotPublish{Published: true, Retryable: true, Message: "down"}},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			tc.failing(host)

			_, err := a.Publish(ctx, publishing("Fine."))

			assert.Equal(t, tc.want, err)
		})
	}
}

func TestSummaryOf_AReviewOverGitLabsLimitIsRefusedNeverCut(t *testing.T) {
	a, _ := initialized(t)
	empty, err := a.summaryOf(publishing("é"), "<!-- m -->")
	require.NoError(t, err)
	room := maxBody - utf8.RuneCountInString(empty)

	_, err = a.summaryOf(publishing(strings.Repeat("é", room+1)), "<!-- m -->")
	assert.NoError(t, err)

	_, err = a.summaryOf(publishing(strings.Repeat("é", room+2)), "<!-- m -->")
	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "the review is 1000001 characters long, and GitLab takes at most 1000000 in one comment"}, err)
}

func TestLinkTo_APathStaysInsideItsLink(t *testing.T) {
	assert.Equal(t, "w/-/blob/h/a%20%28b%29%3F/%5Bc%5D.py#L5", linkTo("w", "h", onLines("a (b)?/[c].py", 5, 5)))
	assert.Equal(t, "w/-/blob/h/README.md?plain=1#L5-7", linkTo("w", "h", onLines("README.md", 5, 7)))
	assert.Empty(t, linkTo("w", "h", surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}))
}
