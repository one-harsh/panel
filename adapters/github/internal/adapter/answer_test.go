package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	said       = "Nothing shows it, see \\#\u200b12\\."
	answeredAt = "**Still a risk** at `9f2c000`. " + said + "\n\n"
)

func answering(t *testing.T, replies ...string) (*Adapter, *MockHost, surfacev1.PublishParams, github.Thread) {
	t.Helper()
	thread := github.Thread{ID: "PRRC_9", Body: resolvedRisk.Body, Replies: replies}
	a, host, params := reopeningRisk(t, github.Access{Resolve: true}, thread)
	risk := &params.Review.Risks[0]
	risk.Reopen, risk.ReopenReason = nil, nil
	risk.Answer = &surfacev1.RiskAnswer{To: "second", Reason: "Nothing shows it, see #12."}
	return a, host, params, thread
}

func TestPublish_AReplyThatDoesNotSettleARiskIsAnswered(t *testing.T) {
	a, host, params, thread := answering(t, "**Still a risk**.\n\n"+layout.AnsweredMarker("first"))
	host.EXPECT().Reply(ctx, 42, thread, answeredAt+layout.AnsweredMarker("second")).Return(nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err, "an answer to an earlier reply is not an answer to this one")
}

func TestPublish_ARetryAnswersNoReplyTwice(t *testing.T) {
	a, _, params, _ := answering(t, "**Still a risk**.\n\n"+layout.AnsweredMarker("second"))

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_ARiskReopenedAndAnsweredGetsOneReply(t *testing.T) {
	a, host, params, thread := answering(t)
	params.Review.Risks[0].Reopen, params.Review.Risks[0].ReopenReason = reopenedRisks()[0].Reopen, reopenedRisks()[0].ReopenReason
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().Unresolve(ctx, pr, thread).Return(true, nil).Once()
	host.EXPECT().Reply(ctx, 42, thread, "**Reopened** at `9f2c000`: raised again on the code as it now is. "+said+"\n\nDrops totals\n\n"+
		reopenedMarker(head)+"\n"+layout.AnsweredMarker("second")).Return(nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_AThreadAlreadyReopenedAtTheHeadIsStillAnswered(t *testing.T) {
	a, host, params, thread := answering(t, "**Reopened**.\n\n"+reopenedMarker(head))
	params.Review.Risks[0].Reopen, params.Review.Risks[0].ReopenReason = reopenedRisks()[0].Reopen, reopenedRisks()[0].ReopenReason
	host.EXPECT().Reply(ctx, 42, thread, answeredAt+layout.AnsweredMarker("second")).Return(nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_AnAnswerGitHubRefusesSaysTheReviewIsOut(t *testing.T) {
	a, host, params, thread := answering(t)
	host.EXPECT().Reply(ctx, 42, thread, answeredAt+layout.AnsweredMarker("second")).Return(&surfacev1.CouldNotRead{Message: "422"}).Once()

	_, err := a.Publish(ctx, params)

	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "answering a reply: 422", Published: true}, err)
}

func TestPublish_AnAnswerWithNoThreadsReadSaysTheReviewIsOut(t *testing.T) {
	a, host := initialized(t, github.Access{Resolve: true})
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Body: markerOf("k1")}}, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, &surfacev1.CouldNotRead{Message: "502", Retryable: true}).Once()
	params := publishing("Fine.")
	id := "r1"
	params.Review.Risks = []surfacev1.Risk{{ID: &id, Answer: &surfacev1.RiskAnswer{To: "second"}}}

	_, err := a.Publish(ctx, params)

	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "answering a reply: 502", Published: true, Retryable: true}, err)
}
