package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func continuesAt(kind, address string) string {
	return "Someone edited this comment, so I no longer rely on this thread. The " + kind + " continues [here](" + address + "). " +
		"I'm leaving this one open so the earlier discussion stays easy to find. The author or a maintainer can resolve it.\n\n" + layout.ContinuedMarker
}

func edited(thread github.Thread) github.Thread {
	thread.Edited = true
	return thread
}

func openedBy(review int64, address string, thread github.Thread) github.Thread {
	thread.ID, thread.Review, thread.URL, thread.Edited, thread.Replies = "new", review, address, false, nil
	return thread
}

func TestPublish_AnOpenFindingWhoseCommentSomeoneEditedGetsANewThread(t *testing.T) {
	a, host := initialized(t, github.Access{Resolve: true})
	params := publishing("Fine.")
	params.Review.Findings = []surfacev1.Finding{finding("f1", onLines(orders, 4, 6))}
	old := edited(threadOf(1, "f1"))
	fresh := openedBy(8, "https://example.test/new", old)
	host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{old}, nil).Once()
	host.EXPECT().Diff(ctx, 42).Return(diff, nil).Once()
	host.EXPECT().Review(ctx, 42, head, github.CommentReview, mock.Anything, mock.MatchedBy(func(comments []github.LineComment) bool {
		return assert.Len(t, comments, 1) && assert.Contains(t, comments[0].Body, layout.ThreadMarker("f1"))
	})).Return(8, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{old, fresh}, nil).Once()
	host.EXPECT().Reply(ctx, 42, old, continuesAt("finding", "https://example.test/new")).Return(nil).Once()

	got, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "f1", Thread: "new"}}, got.Threads)
}

func TestPublish_AnEditedRiskThreadIsToldOnceAndByTheReviewThatReplacedIt(t *testing.T) {
	risk := edited(resolvedRisk)
	told := risk
	told.Replies = []string{continuesAt("risk", "https://example.test/new")}
	for name, tc := range map[string]struct {
		threads []github.Thread
		tells   bool
	}{
		"replaced by this review":    {[]github.Thread{risk, openedBy(7, "https://example.test/new", risk)}, true},
		"told already":               {[]github.Thread{told, openedBy(7, "https://example.test/new", risk)}, false},
		"replaced by an earlier one": {[]github.Thread{risk, openedBy(6, "https://example.test/new", risk)}, false},
		"not replaced":               {[]github.Thread{risk}, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, host, params := reopeningRisk(t, github.Access{Resolve: true}, tc.threads...)
			params.Review.Risks[0].Reopen, params.Review.Risks[0].ReopenReason = nil, nil
			if tc.tells {
				host.EXPECT().Reply(ctx, 42, risk, continuesAt("risk", "https://example.test/new")).Return(nil).Once()
			}

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

func TestPublish_AnEditedThreadOfAClosedFindingIsLeftAsItIs(t *testing.T) {
	a, _, params := reopening(t, github.Access{Resolve: true}, edited(threadOf(1, "f1")))
	params.Review.Findings = nil
	params.Review.Closed = []surfacev1.ClosedFinding{{ID: "f1", Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}, Cause: surfacev1.ClosedFindingCauseFixed}}

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}
