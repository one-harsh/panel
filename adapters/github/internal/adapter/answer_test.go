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
	risk.Answer = &surfacev1.Answer{To: "second", Reason: "Nothing shows it, see #12."}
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
	params.Review.Risks = []surfacev1.Risk{{ID: &id, Answer: &surfacev1.Answer{To: "second"}}}

	_, err := a.Publish(ctx, params)

	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "answering a reply: 502", Published: true, Retryable: true}, err)
}

func TestPublish_AReplyThatDoesNotSettleAFindingIsAnsweredOnce(t *testing.T) {
	const told = "**Still holds** at `9f2c000`. " + said + "\n\n"
	answer := layout.AnsweredMarker("second")
	reopenedReply := "**Reopened** at `9f2c000`: this still holds. Nothing rounds it, see \\#\u200b12\\.\n\n" + reopenedMarker(head) + "\n" + answer
	movedReply := told + "This finding's code moved: it is now at [`app/tax.py:2–3`](https://github.com/acme/shop/blob/" + string(head) + "/app/tax.py#L2-L3).\n\n" +
		layout.MovedMarker(head) + "\n" + answer
	for name, tc := range map[string]struct {
		reopens, moved bool
		replies        []string
		want           string
	}{
		"an earlier one is answered":    {replies: []string{told + layout.AnsweredMarker("first")}, want: told + answer},
		"it is answered":                {replies: []string{told + answer}},
		"with its reopening":            {reopens: true, want: reopenedReply},
		"reopened already at this head": {reopens: true, replies: []string{"**Reopened**.\n\n" + reopenedMarker(head)}, want: told + answer},
		"with its move":                 {moved: true, want: movedReply},
		"its move told already here":    {moved: true, replies: []string{"Moved.\n\n" + layout.MovedMarker(head)}, want: told + answer},
		"reopened, moved and answered":  {reopens: true, moved: true, replies: []string{reopenedReply + "\n" + layout.MovedMarker(head)}},
	} {
		t.Run(name, func(t *testing.T) {
			thread := threadOf(1, "resolved", tc.replies...)
			a, host, params := reopening(t, github.Access{Resolve: true}, thread)
			finding := &params.Review.Findings[0]
			if tc.moved {
				moved := movedFinding("resolved")
				moved.Reopen, moved.Reason = finding.Reopen, finding.Reason
				*finding = moved
			}
			if !tc.reopens {
				finding.Reopen, finding.Reason = nil, nil
			}
			finding.Answer = &surfacev1.Answer{To: "second", Reason: "Nothing shows it, see #12."}
			if tc.want == reopenedReply {
				host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
				host.EXPECT().Unresolve(ctx, pr, thread).Return(true, nil).Once()
			}
			if tc.want != "" {
				host.EXPECT().Reply(ctx, 42, thread, tc.want).Return(nil).Once()
			}

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}
