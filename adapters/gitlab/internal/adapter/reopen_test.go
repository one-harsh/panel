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

func reopeningRisk() surfacev1.PublishParams {
	yes, id, why := true, "r1", "raised again on the code as it now is"
	params := publishing("Fine.")
	params.Review.Risks = []surfacev1.Risk{
		{ID: &id, Anchor: &wholeChange, Source: surfacev1.RiskSourceScout, Reason: "Drops totals", Reopen: &yes, ReopenReason: &why},
		{Source: surfacev1.RiskSourceRules, Reason: "the change edits the rules"},
	}
	return params
}

func riskResolvedBy(by gitlab.Account, replies ...string) gitlab.Discussion {
	thread := riskThread("d1", "k0", "r1", true, replies...)
	thread.ResolvedBy = by
	return thread
}

func TestPublish_ARisksThreadItsAuthorResolvedIsReopenedByAReplyPublishedWithTheReview(t *testing.T) {
	a, host := initialized(t)
	params := reopeningRisk()
	thread := riskResolvedBy(ann)
	discussing(host, thread)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	body := "**Reopened** at `9f2c000`: raised again on the code as it now is.\n\nDrops totals\n\n" + reopenedMarker(head) + "\n" + markerOf("k1") + "\n" + layout.RiskMarker("r1")
	host.EXPECT().AddReply(ctx, "7", 42, "d1", body, false).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).Return(nil).Once()
	// GitLab published the reply and left the thread resolved.
	told := riskResolvedBy(ann, body)
	discussing(host, told, summaryFor(t, a, params, told))
	host.EXPECT().Unresolve(ctx, "7", 42, "d1").Return(nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_ARisksThreadAnotherResolvedOrThisReviewToldIsLeftAsItIs(t *testing.T) {
	for name, thread := range map[string]gitlab.Discussion{
		"a person":    riskResolvedBy(jo),
		"a push":      riskResolvedBy(gitlab.Account{}),
		"a retry":     riskThread("d1", "k0", "r1", false, "**Reopened**.\n\n"+reopenedMarker(head)+"\n"+markerOf("k1")+"\n"+layout.RiskMarker("r1")),
		"another run": riskResolvedBy(ann, "**Reopened**.\n\n"+reopenedMarker(head)+"\n"+markerOf("k0")+"\n"+layout.RiskMarker("r1")),
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := reopeningRisk()
			discussing(host, thread, summaryFor(t, a, params, thread))

			_, err := a.Publish(ctx, params)

			require.NoError(t, err, "and is not told")
		})
	}
}

func TestPublish_ARisksReopeningReplyGitLabRefusesOrDropsIsAFailureWorthRetryingOnlyIfDropped(t *testing.T) {
	for name, tc := range map[string]struct {
		answer    error
		retryable bool
	}{"refused": {&surfacev1.CouldNotRead{Message: "400"}, false}, "dropped": {nil, true}} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := reopeningRisk()
			thread := riskResolvedBy(ann)
			summary := summaryFor(t, a, params, thread)
			discussing(host, thread)
			host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
			host.EXPECT().AddReply(ctx, "7", 42, thread.ID, mock.Anything, false).Return(tc.answer).Once()
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			if tc.answer != nil {
				host.EXPECT().Comment(ctx, "7", 42, summary.Body).Return(nil).Once()
			} else {
				host.EXPECT().PublishDrafts(ctx, "7", 42, summary.Body).Return(nil).Once()
			}
			discussing(host, thread, summary)

			_, err := a.Publish(ctx, params)

			assert.Equal(t, &surfacev1.CouldNotPublish{Published: true, Retryable: tc.retryable,
				Message: "GitLab does not show Panel's reply on the threads of these reopened findings and risks: r1"}, err)
		})
	}
}

func TestPublish_AFindingsRefusedReplyDoesNotHideARisksDroppedOne(t *testing.T) {
	a, host := initialized(t)
	params := reopening()
	params.Review.Risks = reopeningRisk().Review.Risks
	finding, risk := resolvedBy(ann), riskResolvedBy(ann)
	risk.ID = "d2"
	summary := summaryFor(t, a, params, finding, risk)
	discussing(host, finding, risk)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().AddReply(ctx, "7", 42, "d1", mock.Anything, false).Return(&surfacev1.CouldNotRead{Message: "400"}).Once()
	host.EXPECT().AddReply(ctx, "7", 42, "d2", mock.Anything, false).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, summary.Body).Return(nil).Once()
	discussing(host, finding, risk, summary)

	_, err := a.Publish(ctx, params)

	assert.Equal(t, &surfacev1.CouldNotPublish{Published: true,
		Message: "GitLab does not show Panel's reply on the threads of these reopened findings and risks: resolved, r1"}, err)
}
