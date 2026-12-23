package adapter

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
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
	body, err := bodyOf(publishing("Ask @ada.").Review, "<!-- m -->")

	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(body, "# Approvable\n\nAsk @\u200bada"), body)
	assert.True(t, strings.HasSuffix(body, "\n\n<!-- m -->"), body)
}

// A retry finds the review by its marker, and an opened comment would hide
// what follows it, so no text of the review's starts or ends one.
func TestBodyOf_TheMarkerIsTheOnlyHiddenComment(t *testing.T) {
	hiding, path := "--> <!-- hidden", "orders.py"
	review := publishing(hiding).Review
	review.Findings = []surfacev1.Finding{{
		Severity: surfacev1.FindingSeverityBlocking, Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path},
		Substance: surfacev1.Substance{Problem: hiding, Impact: hiding, Remedy: hiding, Proposal: &hiding},
	}}

	body, err := bodyOf(review, "<!-- m -->")

	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(body, "```\n"+hiding+"\n```"), "a proposal is code, where nothing is a comment")
	outside := strings.Replace(body, "```\n"+hiding+"\n```", "", 1)
	assert.Equal(t, 1, strings.Count(outside, "<!--"), body)
	assert.Equal(t, 1, strings.Count(outside, "-->"), body)
}

func TestBodyOf_AReviewOverGitHubsLimitIsRefusedSayingWhy(t *testing.T) {
	empty, err := bodyOf(publishing("é").Review, "<!-- m -->")
	require.NoError(t, err)
	room := 65_536 - utf8.RuneCountInString(empty)

	_, err = bodyOf(publishing(strings.Repeat("é", room+1)).Review, "<!-- m -->")
	assert.NoError(t, err, "characters are counted, not bytes")

	_, err = bodyOf(publishing(strings.Repeat("é", room+2)).Review, "<!-- m -->")
	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "the review is 65537 characters long, and GitHub takes at most 65536 in one post"}, err)
}

func TestPublish_PostsTheReviewOnTheHeadReviewed(t *testing.T) {
	a, host := initialized(t, github.Access{})
	body, err := bodyOf(publishing("Fine.").Review, markerOf("k1"))
	require.NoError(t, err)
	host.EXPECT().OwnReviews(ctx, 42).Return([]string{"An earlier review." + markerOf("k0")}, nil).Once()
	host.EXPECT().Review(ctx, 42, head, body).Return(nil).Once()

	got, err := a.Publish(ctx, publishing("Fine."))

	require.NoError(t, err)
	assert.Equal(t, surfacev1.PublishResult{Threads: []surfacev1.Placement{}}, got)
}

func TestPublish_AReviewAlreadyOutUnderItsKeyIsNotPublishedAgain(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return([]string{"# Approvable\r\n\r\n" + markerOf("k1")}, nil).Once()

	_, err := a.Publish(ctx, publishing("Fine."))

	assert.NoError(t, err)
}

func TestPublish_WhatCannotBePublishedReachesNoHost(t *testing.T) {
	elsewhere := publishing("Fine.")
	elsewhere.Change.Repository = "acme/ledger"
	for name, params := range map[string]surfacev1.PublishParams{
		"another repository's review": elsewhere,
		"a review over the limit":     publishing(strings.Repeat("x", 70_000)),
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := initialized(t, github.Access{})

			_, err := a.Publish(ctx, params)

			var failed *surfacev1.CouldNotPublish
			require.ErrorAs(t, err, &failed)
			assert.False(t, failed.Published)
			assert.False(t, failed.Retryable)
		})
	}
}

// Whichever request failed, nothing is known to be visible, so Panel may try
// again wherever GitHub's failure says that it may help.
func TestPublish_AFailureSaysNothingIsPublishedAndWhetherToTryAgain(t *testing.T) {
	refused := &surfacev1.NotPermitted{Message: "403"}
	for name, tc := range map[string]struct{ failure, want error }{
		"GitHub down, or its answer lost":        {&surfacev1.CouldNotRead{Message: "502", Retryable: true}, &surfacev1.CouldNotPublish{Message: "502", Retryable: true}},
		"a commit no longer in the pull request": {&surfacev1.CouldNotRead{Message: "422"}, &surfacev1.CouldNotPublish{Message: "422"}},
		"a pull request gone":                    {&surfacev1.NotThisAdapters{Message: "404"}, &surfacev1.CouldNotPublish{Message: "404"}},
		"not permitted":                          {refused, refused},
		"anything else":                          {errors.New("odd"), &surfacev1.CouldNotPublish{Message: "odd"}},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t, github.Access{})
			host.EXPECT().OwnReviews(ctx, 42).Return(nil, tc.failure).Once()
			_, err := a.Publish(ctx, publishing("Fine."))
			assert.Equal(t, tc.want, err, "looking for the review")

			host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Once()
			host.EXPECT().Review(ctx, 42, head, mock.Anything).Return(tc.failure).Once()
			_, err = a.Publish(ctx, publishing("Fine."))
			assert.Equal(t, tc.want, err, "posting it")
		})
	}
}
