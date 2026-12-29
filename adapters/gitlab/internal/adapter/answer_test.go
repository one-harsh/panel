package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func answering() surfacev1.PublishParams {
	params := reopeningRisk()
	risk := &params.Review.Risks[0]
	risk.Reopen, risk.ReopenReason = nil, nil
	risk.Answer = &surfacev1.RiskAnswer{To: "second", Reason: "Nothing shows it"}
	return params
}

func answerTo(to, key string) string {
	return "**Still a risk** at `9f2c000`. Nothing shows it\n\n" + layout.AnsweredMarker(to) + "\n" + markerOf(key) + "\n" + layout.RiskMarker("r1")
}

func TestPublish_AReplyThatDoesNotSettleARiskIsAnsweredLeavingItsThreadAsItIs(t *testing.T) {
	reopenedHere := "**Reopened**.\n\n" + reopenedMarker(head) + "\n" + markerOf("k0") + "\n" + layout.RiskMarker("r1")
	for name, tc := range map[string]struct {
		reopen bool
		thread gitlab.Discussion
	}{
		"an open thread":                    {thread: riskThread("d1", "k0", "r1", false)},
		"one a push resolved":               {thread: riskResolvedBy(gitlab.Account{})},
		"one answered before":               {thread: riskThread("d1", "k0", "r1", false, answerTo("first", "k0"))},
		"one reopened already at this head": {reopen: true, thread: riskResolvedBy(ann, reopenedHere)},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := answering()
			if tc.reopen {
				params.Review.Risks[0].Reopen = reopeningRisk().Review.Risks[0].Reopen
			}
			discussing(host, tc.thread)
			host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
			host.EXPECT().AddReply(ctx, "7", 42, "d1", answerTo("second", "k1"), tc.thread.Resolved).Return(nil).Once()
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).Return(nil).Once()
			told := tc.thread
			told.Replies = append(told.Replies, answerTo("second", "k1"))
			discussing(host, told, summaryFor(t, a, params, told))

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

func TestPublish_ARiskReopenedAndAnsweredGetsOneReply(t *testing.T) {
	a, host := initialized(t)
	params := reopeningRisk()
	params.Review.Risks[0].Answer = answering().Review.Risks[0].Answer
	thread := riskResolvedBy(ann)
	discussing(host, thread)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	body := "**Reopened** at `9f2c000`: raised again on the code as it now is. Nothing shows it\n\nDrops totals\n\n" +
		reopenedMarker(head) + "\n" + markerOf("k1") + "\n" + layout.AnsweredMarker("second") + "\n" + layout.RiskMarker("r1")
	host.EXPECT().AddReply(ctx, "7", 42, "d1", body, false).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).Return(nil).Once()
	told := riskThread("d1", "k0", "r1", false, body)
	discussing(host, told, summaryFor(t, a, params, told))

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_ARetryAnswersNoReplyTwice(t *testing.T) {
	a, host := initialized(t)
	params := answering()
	thread := riskThread("d1", "k0", "r1", false, answerTo("second", "k1"))
	discussing(host, thread, summaryFor(t, a, params, thread))

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_AnAnswerGitLabRefusesOrDropsSaysTheReviewIsOut(t *testing.T) {
	for name, tc := range map[string]struct {
		answer    error
		retryable bool
	}{
		"refused": {answer: &surfacev1.CouldNotRead{Message: "400"}},
		"dropped": {retryable: true},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := answering()
			thread := riskThread("d1", "k0", "r1", false)
			discussing(host, thread)
			host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
			host.EXPECT().AddReply(ctx, "7", 42, "d1", answerTo("second", "k1"), false).Return(tc.answer).Once()
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			if tc.answer == nil {
				host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).Return(nil).Once()
			} else {
				host.EXPECT().Comment(ctx, "7", 42, mock.Anything).Return(nil).Once()
			}
			discussing(host, thread, summaryFor(t, a, params, thread))

			_, err := a.Publish(ctx, params)

			assert.Equal(t, &surfacev1.CouldNotPublish{Published: true, Retryable: tc.retryable,
				Message: "GitLab does not show Panel's reply on the threads of these answered risks: r1"}, err)
		})
	}
}

// An answer does not count as the reply that tells a risk closed.
func TestPublish_ARiskAnsweredThenWithdrawnIsStillTold(t *testing.T) {
	a, host := initialized(t)
	params := publishing("Fine.")
	params.Review.ClosedRisks = []surfacev1.ClosedRisk{{ID: "r1", Anchor: wholeChange, Risk: "Drops totals", Cause: surfacev1.ClosedRiskCauseWithdrawn, At: head}}
	thread := riskThread("d1", "k0", "r1", false, answerTo("first", "k0"))
	summary := summaryFor(t, a, params, thread)
	discussing(host, thread, summary)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().AddReply(ctx, "7", 42, "d1", mock.Anything, true).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, "").Return(nil).Once()
	discussing(host, riskThread("d1", "k0", "r1", true, answerTo("first", "k0"), replyBy("k1", "r1")), summary)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}
