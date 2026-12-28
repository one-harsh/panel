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

func reopening() surfacev1.PublishParams {
	yes, reason := true, "Nothing rounds it."
	reopened := finding("resolved", advisory, onLines("orders.py", 4, 6))
	reopened.Reopen, reopened.Reason = &yes, &reason
	return publishing("Fine.", reopened)
}

func resolvedBy(by gitlab.Account, replies ...string) gitlab.Discussion {
	thread := opened("d1", "resolved", true, replies...)
	thread.ResolvedBy = by
	return thread
}

func reopenedBy(key string, at surfacev1.Revision) string {
	return "**Reopened**.\n\n" + reopenedMarker(at) + "\n" + markerOf(key) + "\n" + layout.ThreadMarker("resolved")
}

func TestPublish_AThreadItsAuthorResolvedIsReopenedByAReplyPublishedWithTheReview(t *testing.T) {
	a, host := initialized(t)
	thread := resolvedBy(ann, reopenedBy("k0", moved))
	discussing(host, thread)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	body := "**Reopened** at `9f2c000`: this still holds. Nothing rounds it\\.\n\n" + reopenedMarker(head) + "\n" + markerOf("k1") + "\n" + layout.ThreadMarker("resolved")
	host.EXPECT().AddReply(ctx, "7", 42, "d1", body, false).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var summary string
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, body string) error {
		summary = body
		return nil
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		told := opened("d1", "resolved", false, append(thread.Replies, body)...)
		return []gitlab.Discussion{told, {ID: "summary", Note: 400, Body: summary}}, nil
	}).Once()

	_, err := a.Publish(ctx, reopening())

	require.NoError(t, err, "a thread told at an earlier head is told again")
}

func TestPublish_AThreadAnotherResolvedSinceIsLeftAsItIs(t *testing.T) {
	for name, by := range map[string]gitlab.Account{"a person": {ID: 12, Username: "jo"}, "a push": {}} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := reopening()
			thread := resolvedBy(by)
			discussing(host, thread, summaryFor(t, a, params, thread))

			_, err := a.Publish(ctx, params)

			require.NoError(t, err, "and is not told")
		})
	}
}

// GitLab can publish the reply and leave its thread resolved.
func TestPublish_ARetryReopensOnlyAThreadThisReviewToldThatIsStillResolved(t *testing.T) {
	for name, tc := range map[string]struct {
		told     string
		answer   error
		reopened bool
		want     error
	}{
		"this review":                        {reopenedBy("k1", head), nil, true, nil},
		"this review, failing again":         {reopenedBy("k1", head), down, true, &surfacev1.CouldNotPublish{Published: true, Retryable: true, Message: "down"}},
		"an earlier review at the same head": {reopenedBy("k0", head), nil, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := reopening()
			thread := resolvedBy(ann, tc.told)
			discussing(host, thread, summaryFor(t, a, params, thread))
			if tc.reopened {
				host.EXPECT().Unresolve(ctx, "7", 42, "d1").Return(tc.answer).Once()
			}

			_, err := a.Publish(ctx, params)

			assert.Equal(t, tc.want, err)
		})
	}
}

func TestPublish_AReplyThatReopenedAThreadDoesNotTellItsClosing(t *testing.T) {
	a, host := initialized(t)
	params := closing(closed("resolved", surfacev1.ClosedFindingCauseFixed))
	thread := opened("d1", "resolved", false, reopenedBy("k0", moved))
	summary := summaryFor(t, a, params, thread)
	discussing(host, thread, summary)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().AddReply(ctx, "7", 42, "d1", mock.Anything, true).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, "").Return(nil).Once()
	discussing(host, opened("d1", "resolved", true, reopenedBy("k0", moved), replyBy("k1", "resolved")), summary)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}
