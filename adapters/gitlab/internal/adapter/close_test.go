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

func closed(id string, cause surfacev1.ClosedFindingCause) surfacev1.ClosedFinding {
	at, reason := head, "It rounds once."
	return surfacev1.ClosedFinding{ID: id, Cause: cause, Anchor: onLines("orders.py", 4, 6), Problem: id + " drifts", At: &at, Reason: &reason}
}

func closing(closed ...surfacev1.ClosedFinding) surfacev1.PublishParams {
	params := publishing("Fine.")
	params.Review.Closed = closed
	return params
}

// Panel's reply, as the review with this key gave it.
func replyBy(key, finding string) string {
	return "**Fixed**.\n\n" + markerOf(key) + "\n" + layout.ThreadMarker(finding)
}

// A thread an earlier review opened.
func opened(id, finding string, resolved bool, replies ...string) gitlab.Discussion {
	return gitlab.Discussion{ID: id, Note: 301, Body: threadBy("k0", finding), Replies: replies, Resolved: resolved}
}

func discussing(host *MockHost, discussions ...gitlab.Discussion) {
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return(discussions, nil).Once()
}

func summaryFor(t *testing.T, a *Adapter, params surfacev1.PublishParams, threads ...gitlab.Discussion) gitlab.Discussion {
	t.Helper()
	shown := visible{threads: map[string]gitlab.Discussion{}}
	for _, thread := range threads {
		id, _ := layout.HeldIn(thread.Body)
		shown.threads[id] = thread
	}
	body, err := a.summaryOf(params, shown, markerOf(params.Key))
	require.NoError(t, err)
	return gitlab.Discussion{ID: "summary", Note: 400, Body: body}
}

func TestPublish_AClosedFindingsThreadGetsOneReplyWithTheReviewAndIsResolvedUnlessAccepted(t *testing.T) {
	a, host := initialized(t)
	by, disagrees := "ann", false
	accepted := closed("accepted", surfacev1.ClosedFindingCauseAccepted)
	accepted.By, accepted.Concurs = &by, &disagrees
	withdrawn := closed("withdrawn", surfacev1.ClosedFindingCauseWithdrawn)
	params := closing(closed("fixed", surfacev1.ClosedFindingCauseFixed), withdrawn, accepted, closed("settled", surfacev1.ClosedFindingCauseAccepted),
		closed("told", surfacev1.ClosedFindingCauseFixed), closed("person", surfacev1.ClosedFindingCauseResolvedByPerson), closed("unthreaded", surfacev1.ClosedFindingCauseFixed))
	left := finding("left", advisory, wholeChange)
	left.RemainsOf = &withdrawn.ID
	params.Review.Findings = []surfacev1.Finding{left}
	// Someone reopened the thread that was told.
	threads := []gitlab.Discussion{opened("d1", "fixed", false, "An answer to a question."), opened("d2", "withdrawn", false),
		opened("d3", "accepted", false), opened("d4", "settled", true), opened("d5", "told", false, replyBy("k0", "told")), opened("d6", "person", true)}
	discussing(host, threads...)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
	for i, want := range []struct {
		said    string
		resolve bool
	}{
		{"**Fixed** at `9f2c000`. It rounds once\\.", true},
		{"**Withdrawn** at `9f2c000`. It rounds once\\.\n\n**What remains, as an advisory:** left drifts", true},
		{"**Accepted** at `9f2c000` by ann. Panel does not agree it is harmless. It rounds once\\.", false},
		// Its author resolved the thread, and the reply does not reopen it.
		{"**Accepted** at `9f2c000`. It rounds once\\.", true},
	} {
		body := want.said + "\n\n" + markerOf("k1") + "\n" + layout.ThreadMarker(params.Review.Closed[i].ID)
		host.EXPECT().AddReply(ctx, "7", 42, threads[i].ID, body, want.resolve).RunAndReturn(func(_ context.Context, _ string, _ int, _, body string, resolve bool) error {
			threads[i].Replies, threads[i].Resolved = append(threads[i].Replies, body), resolve
			return nil
		}).Once()
	}
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var summary string
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, body string) error {
		summary = body
		return nil
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return append(threads, gitlab.Discussion{Note: 400, Body: summary}), nil
	}).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Contains(t, summary, "2 fixed ([`orders.py:4–6`]("+mr.Web+"/-/merge_requests/42#note_301)")
	assert.Contains(t, summary, "More on their threads.")
	assert.Contains(t, summary, "unthreaded drifts", "with no thread, the summary tells it")
}

func TestPublish_ARetryPublishesOnlyTheReplyThatIsMissing(t *testing.T) {
	a, host := initialized(t)
	params := closing(closed("fixed", surfacev1.ClosedFindingCauseFixed), closed("told", surfacev1.ClosedFindingCauseFixed))
	untold, told := opened("d1", "fixed", false), opened("d2", "told", true, replyBy("k1", "told"))
	summary := summaryFor(t, a, params, untold, told)
	discussing(host, untold, told, summary)
	host.EXPECT().Drafts(ctx, "7", 42).Return([]gitlab.Draft{{ID: 5, Body: replyBy("k1", "told")}}, nil).Once()
	host.EXPECT().DeleteDraft(ctx, "7", 42, int64(5)).Return(nil).Once()
	host.EXPECT().AddReply(ctx, "7", 42, "d1", mock.Anything, true).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, "").Return(nil).Once()
	discussing(host, opened("d1", "fixed", true, replyBy("k1", "fixed")), told, summary)

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_AThreadThisReviewRepliedOnAndLeftOpenIsResolved(t *testing.T) {
	a, host := initialized(t)
	params := closing(closed("fixed", surfacev1.ClosedFindingCauseFixed), closed("accepted", surfacev1.ClosedFindingCauseAccepted), closed("reopened", surfacev1.ClosedFindingCauseFixed))
	threads := []gitlab.Discussion{opened("d1", "fixed", false, replyBy("k1", "fixed")), opened("d2", "accepted", false, replyBy("k1", "accepted")),
		opened("d3", "reopened", false, replyBy("k0", "reopened"))}
	discussing(host, append(threads, summaryFor(t, a, params, threads...))...)
	host.EXPECT().Resolve(ctx, "7", 42, "d1").Return(down).Once()

	_, err := a.Publish(ctx, params)

	assert.Equal(t, &surfacev1.CouldNotPublish{Published: true, Retryable: true, Message: "down"}, err)
}

func TestPublish_AReplyGitLabRefusesOrDropsDoesNotStopTheReviewAndIsAFailureWorthRetryingOnlyIfDropped(t *testing.T) {
	for name, tc := range map[string]struct {
		answer    error
		retryable bool
	}{"refused": {&surfacev1.CouldNotRead{Message: "400"}, false}, "dropped": {nil, true}} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := closing(closed("fixed", surfacev1.ClosedFindingCauseFixed))
			thread := opened("d1", "fixed", false)
			summary := summaryFor(t, a, params, thread)
			discussing(host, thread)
			host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
			host.EXPECT().AddReply(ctx, "7", 42, "d1", mock.Anything, true).Return(tc.answer).Once()
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			if tc.answer != nil {
				host.EXPECT().Comment(ctx, "7", 42, summary.Body).Return(nil).Once()
			} else {
				host.EXPECT().PublishDrafts(ctx, "7", 42, summary.Body).Return(nil).Once()
			}
			discussing(host, thread, summary)

			_, err := a.Publish(ctx, params)

			assert.Equal(t, &surfacev1.CouldNotPublish{Published: true, Retryable: tc.retryable,
				Message: "GitLab does not show Panel's reply on the threads of these closed findings and risks: fixed"}, err)
		})
	}
}

func riskThread(id, key, risk string, resolved bool, replies ...string) gitlab.Discussion {
	return gitlab.Discussion{ID: id, Note: 302, Body: "Risk.\n\n" + markerOf(key) + "\n" + layout.RiskMarker(risk), Replies: replies, Resolved: resolved}
}

func TestPublish_AClosedRisksThreadGetsOneReplyWithTheReviewAndIsResolved(t *testing.T) {
	a, host := initialized(t)
	params := publishing("Fine.")
	for _, id := range []string{"r1", "told", "unthreaded"} {
		params.Review.ClosedRisks = append(params.Review.ClosedRisks, surfacev1.ClosedRisk{ID: id, Anchor: onFile("orders.py"), Risk: "Drops totals", Cause: surfacev1.ClosedRiskCauseNoLongerStands, At: head})
	}
	params.Review.ClosedRisks = append(params.Review.ClosedRisks, surfacev1.ClosedRisk{ID: "person", Anchor: onFile("orders.py"), Risk: "Drops totals", Cause: surfacev1.ClosedRiskCauseResolvedByPerson, At: head})
	told := "**No longer a risk**.\n\n" + markerOf("k0") + "\n" + layout.RiskMarker("told")
	threads := []gitlab.Discussion{riskThread("d1", "k0", "r1", false), riskThread("d2", "k0", "told", false, told), riskThread("d3", "k0", "person", true)}
	discussing(host, threads...)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	body := "**No longer a risk** at `9f2c000`: it is no longer raised as a risk.\n\n" + markerOf("k1") + "\n" + layout.RiskMarker("r1")
	host.EXPECT().AddReply(ctx, "7", 42, "d1", body, true).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).Return(nil).Once()
	// GitLab published the reply and left the thread open.
	after := []gitlab.Discussion{riskThread("d1", "k0", "r1", false, body), threads[1], threads[2]}
	discussing(host, append(after, summaryFor(t, a, params, after...))...)
	host.EXPECT().Resolve(ctx, "7", 42, "d1").Return(nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_ARetryTellsNoClosedRisksThreadTwice(t *testing.T) {
	a, host := initialized(t)
	params := publishing("Fine.")
	params.Review.ClosedRisks = []surfacev1.ClosedRisk{{ID: "r1", Anchor: onFile("orders.py"), Risk: "Drops totals", Cause: surfacev1.ClosedRiskCauseNoLongerStands, At: head}}
	thread := riskThread("d1", "k0", "r1", true, "Closed.\n\n"+markerOf("k1")+"\n"+layout.RiskMarker("r1"))
	discussing(host, thread, summaryFor(t, a, params, thread))

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_AClosedRisksReplyGitLabDropsIsAFailureWorthRetrying(t *testing.T) {
	a, host := initialized(t)
	params := publishing("Fine.")
	params.Review.ClosedRisks = []surfacev1.ClosedRisk{{ID: "r1", Anchor: onFile("orders.py"), Risk: "Drops totals", Cause: surfacev1.ClosedRiskCauseNoLongerStands, At: head}}
	thread := riskThread("d1", "k0", "r1", false)
	summary := summaryFor(t, a, params, thread)
	discussing(host, thread)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().AddReply(ctx, "7", 42, "d1", mock.Anything, true).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, summary.Body).Return(nil).Once()
	discussing(host, thread, summary)

	_, err := a.Publish(ctx, params)

	assert.Equal(t, &surfacev1.CouldNotPublish{Published: true, Retryable: true,
		Message: "GitLab does not show Panel's reply on the threads of these closed findings and risks: r1"}, err)
}
