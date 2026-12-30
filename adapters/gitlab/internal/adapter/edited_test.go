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

const freshAddress = "https://gitlab.example.test/acme/tools/shop/-/merge_requests/42#note_305"

func continuesHere(kind string) string {
	return "Someone edited this comment, so I no longer rely on this thread. The " + kind + " continues [here](" + freshAddress + "). " +
		"I'm leaving this one open so the earlier discussion stays easy to find. The author or a maintainer can resolve it.\n\n" + layout.ContinuedMarker
}

func openedBy(key string, old gitlab.Discussion) gitlab.Discussion {
	id, _ := layout.HeldIn(old.Body)
	fresh := gitlab.Discussion{ID: "new", Note: 305, Body: threadBy(key, id)}
	if _, risk := layout.RiskOf(old.Body); risk {
		fresh.Body = riskThread("new", key, id, false).Body
	}
	return fresh
}

func TestPublish_AnOpenFindingWhoseCommentSomeoneEditedGetsANewThread(t *testing.T) {
	a, host := initialized(t)
	params := publishing("Fine.", finding("f1", advisory, onLines("orders.py", 4, 6)))
	old := opened("d1", "f1", true)
	old.Edited, old.ResolvedBy = true, jo
	fresh := openedBy("k1", old)
	discussing(host, old)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
	host.EXPECT().AddDraft(ctx, "7", 42, mock.MatchedBy(func(body string) bool { return assert.Contains(t, body, layout.ThreadMarker("f1")) }), mock.Anything).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).Return(nil).Once()
	discussing(host, old, fresh, summaryFor(t, a, params, fresh))
	host.EXPECT().Reply(ctx, "7", 42, "d1", continuesHere("finding")).Return(nil).Once()

	got, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "f1", Thread: "new"}}, got.Threads)
}

func TestPublish_AnEditedRiskThreadIsToldOnceAndByTheReviewThatReplacedIt(t *testing.T) {
	risk := riskThread("d1", "k0", "r1", false)
	risk.Edited = true
	told := risk
	told.Replies = []string{continuesHere("risk")}
	for name, tc := range map[string]struct {
		old   gitlab.Discussion
		by    string
		tells bool
	}{
		"replaced by this review":    {risk, "k1", true},
		"told already":               {told, "k1", false},
		"replaced by an earlier one": {risk, "k0", false},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			params := reopeningRisk()
			params.Review.Risks[0].Reopen, params.Review.Risks[0].ReopenReason = nil, nil
			fresh := openedBy(tc.by, tc.old)
			discussing(host, tc.old, fresh, summaryFor(t, a, params, fresh))
			if tc.tells {
				host.EXPECT().Reply(ctx, "7", 42, "d1", continuesHere("risk")).Return(nil).Once()
			}

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

func TestPublish_AnEditedThreadOfAClosedFindingIsLeftAsItIs(t *testing.T) {
	a, host := initialized(t)
	params := publishing("Fine.")
	params.Review.Closed = []surfacev1.ClosedFinding{{ID: "f1", Anchor: wholeChange, Problem: "Drifts.", Cause: surfacev1.ClosedFindingCauseFixed}}
	old := opened("d1", "f1", false)
	old.Edited = true
	discussing(host, old, summaryFor(t, a, params))

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}
