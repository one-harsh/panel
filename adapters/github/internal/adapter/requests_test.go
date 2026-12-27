package adapter

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func acting(request surfacev1.ActionsRequestChanges) surfacev1.PublishParams {
	params := publishing("Fine.")
	params.Actions.RequestChanges = request
	return params
}

func TestInitialize_DeclaresApprovingAndRequestingChangesOnlyWhereTheyCountAndCanBeWithdrawn(t *testing.T) {
	own := pr
	own.Own = true
	for name, tc := range map[string]struct {
		pr                       github.PullRequest
		rules                    github.TargetRules
		approves, requestChanges bool
		log                      string
	}{
		"an approval required, and the App may dismiss": {pr, github.TargetRules{RequirePullRequest: true, RequireApproval: true, AllowDismissing: true}, true, true, ""},
		"no approval required":                          {pr, github.TargetRules{RequirePullRequest: true, AllowDismissing: true}, false, true, "requires no approval"},
		"the App may not dismiss":                       {pr, github.TargetRules{RequirePullRequest: true, RequireApproval: true}, false, false, "could not take back an approval or a request for changes"},
		"no pull request required":                      {pr, github.TargetRules{AllowDismissing: true}, false, false, "the target branch does not require a pull request"},
		"the App opened it itself":                      {own, github.TargetRules{}, false, false, "the App opened this pull request itself"},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			host.EXPECT().Open(ctx, "acme", "shop").Return(github.Access{Issues: true, React: true, Checks: true, Record: true, Resolve: true, Request: true}, nil).Once()
			host.EXPECT().PullRequest(ctx, 42).Return(tc.pr, nil).Once()
			if !tc.pr.Own {
				host.EXPECT().TargetRules(ctx, pr).Return(tc.rules, nil).Once()
			}
			var log strings.Builder

			got, err := New(host, &log).Initialize(ctx, asked)

			require.NoError(t, err)
			assert.Equal(t, tc.approves, *got.Capabilities.Actions.Approve)
			assert.Equal(t, tc.requestChanges, *got.Capabilities.Actions.RequestChanges)
			if tc.log == "" {
				assert.Empty(t, log.String())
				return
			}
			assert.Contains(t, log.String(), tc.log)
			assert.Equal(t, 1, strings.Count(log.String(), "\n"))
		})
	}
}

func TestPublish_AReviewSaysWhatPanelCannotDoWhereItMayNotDismiss(t *testing.T) {
	const (
		cannotRequest = "Panel can't request changes on this pull request, because its App isn't allowed to take a request back."
		requestStands = "Panel could not take back its earlier request for changes, so someone who may dismiss reviews has to dismiss it."
		approved      = "Panel could not take back its earlier approval, so someone who may dismiss reviews has to dismiss it."
	)
	approval := []github.Review{{ID: 4, Approves: true}}
	for name, tc := range map[string]struct {
		rules   github.TargetRules
		outcome surfacev1.Outcome
		before  []github.Review
		says    string
	}{
		"blocked, no way to withdraw":          {github.TargetRules{RequirePullRequest: true}, surfacev1.OutcomeBlocked, standing, cannotRequest},
		"needs a person, a request standing":   {github.TargetRules{RequirePullRequest: true}, surfacev1.OutcomeNeedsAPerson, standing, requestStands},
		"needs a person, an approval standing": {github.TargetRules{RequirePullRequest: true}, surfacev1.OutcomeNeedsAPerson, approval, approved},
		"blocked, an approval standing":        {github.TargetRules{RequirePullRequest: true}, surfacev1.OutcomeBlocked, approval, approved + "\n\n" + cannotRequest},
		"approvable, an approval standing":     {github.TargetRules{RequirePullRequest: true}, surfacev1.OutcomeApprovableClean, approval, ""},
		"approvable, none standing":            {github.TargetRules{RequirePullRequest: true}, surfacev1.OutcomeApprovableClean, []github.Review{{ID: 5}}, ""},
		"blocked, and it may withdraw":         {github.TargetRules{RequirePullRequest: true, AllowDismissing: true}, surfacev1.OutcomeBlocked, standing, ""},
		"blocked, nothing to hold up":          {github.TargetRules{}, surfacev1.OutcomeBlocked, standing, ""},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			host.EXPECT().Open(ctx, "acme", "shop").Return(github.Access{Request: true}, nil).Once()
			host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
			host.EXPECT().TargetRules(ctx, pr).Return(tc.rules, nil).Once()
			a := New(host, io.Discard)
			_, err := a.Initialize(ctx, asked)
			require.NoError(t, err)
			host.EXPECT().OwnReviews(ctx, 42).Return(tc.before, nil).Once()
			host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Twice()
			host.EXPECT().Diff(ctx, 42).Return(nil, nil).Once()
			var body string
			host.EXPECT().Review(ctx, 42, head, github.CommentReview, mock.Anything, mock.Anything).RunAndReturn(
				func(_ context.Context, _ int, _ surfacev1.Revision, _ github.ReviewEvent, posted string, _ []github.LineComment) (int64, error) {
					body = posted
					return 7, nil
				}).Once()
			params := acting(surfacev1.ActionsRequestChangesLeave)
			params.Review.Verdict.Outcome = tc.outcome

			_, err = a.Publish(ctx, params)

			require.NoError(t, err)
			if tc.says == "" {
				assert.NotContains(t, body, "request")
				assert.NotContains(t, body, "approval")
				return
			}
			assert.Contains(t, body, "\n\n"+tc.says+"\n\nFine\\.\n\n")
		})
	}
}

func TestInitialize_ARefusalToTellTheRulesetsIsLogged(t *testing.T) {
	host := NewMockHost(t)
	host.EXPECT().Open(ctx, "acme", "shop").Return(github.Access{Request: true}, nil).Once()
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().TargetRules(ctx, pr).Return(github.TargetRules{RequirePullRequest: true, RequireApproval: true, AllowDismissing: true, RulesetsRefused: "403 Forbidden"}, nil).Once()
	var log strings.Builder

	got, err := New(host, &log).Initialize(ctx, asked)

	require.NoError(t, err)
	assert.True(t, *got.Capabilities.Actions.RequestChanges)
	assert.Contains(t, log.String(), "only its classic protection counts: 403 Forbidden\n")
}

func TestInitialize_RulesThatCannotBeReadAreAnErrorNeverTakenAsNone(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "502", Retryable: true}
	host := NewMockHost(t)
	host.EXPECT().Open(ctx, "acme", "shop").Return(github.Access{Request: true}, nil).Once()
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().TargetRules(ctx, pr).Return(github.TargetRules{}, down).Once()

	_, err := New(host, &strings.Builder{}).Initialize(ctx, asked)

	assert.Same(t, down, err)
}

// The review itself approves or makes the request, also when GitHub refuses its
// line comments and it is posted again without them.
func TestPublish_AReviewPostedAgainWithoutItsLinesStillActs(t *testing.T) {
	for event, actions := range map[github.ReviewEvent]surfacev1.Actions{
		github.ApproveReview:        {Approve: true, RequestChanges: surfacev1.ActionsRequestChangesLeave},
		github.RequestChangesReview: {RequestChanges: surfacev1.ActionsRequestChangesSet},
		github.CommentReview:        {RequestChanges: surfacev1.ActionsRequestChangesLeave},
	} {
		t.Run(string(event), func(t *testing.T) {
			a, host := initialized(t, github.Access{})
			host.EXPECT().OwnReviews(ctx, 42).Return(standing, nil).Once()
			host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Twice()
			host.EXPECT().Diff(ctx, 42).Return(diff, nil).Once()
			params := drifting()
			params.Actions = actions
			host.EXPECT().Review(ctx, 42, head, event, mock.Anything, mock.MatchedBy(func(on []github.LineComment) bool { return len(on) == 3 })).
				Return(0, &github.Refused{Failure: &surfacev1.CouldNotRead{Message: "422"}}).Once()
			host.EXPECT().Review(ctx, 42, head, event, mock.Anything, []github.LineComment(nil)).Return(7, nil).Once()

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

var standing = []github.Review{{ID: 4, RequestsChanges: true}, {ID: 5}, {ID: 6, RequestsChanges: true}}

func TestPublish_EveryStandingRequestIsWithdrawnOnceTheNewReviewIsOut(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return(standing, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Twice()
	host.EXPECT().Diff(ctx, 42).Return(nil, nil).Once()
	review := host.EXPECT().Review(ctx, 42, head, github.CommentReview, mock.Anything, mock.Anything).Return(7, nil).Once()
	for _, id := range []int64{4, 6} {
		host.EXPECT().Dismiss(ctx, 42, id, "Panel's latest review does not request changes.").Return(nil).Once().NotBefore(review)
	}

	_, err := a.Publish(ctx, acting(surfacev1.ActionsRequestChangesWithdraw))

	require.NoError(t, err)
}

func TestPublish_ARetryWithdrawsOnlyWhatStillStandsFromBeforeItsReview(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{
		{ID: 4}, {ID: 6, RequestsChanges: true}, {ID: 7, Body: markerOf("k1")}, {ID: 8, Body: markerOf("k2"), RequestsChanges: true},
	}, nil).Once()
	host.EXPECT().Dismiss(ctx, 42, int64(6), withdrawals[request]).Return(nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Once()

	_, err := a.Publish(ctx, acting(surfacev1.ActionsRequestChangesWithdraw))

	require.NoError(t, err)
}

// One request that cannot be withdrawn stops neither the next nor the record,
// and the failure still says that the review is out.
func TestPublish_ARequestThatCannotBeWithdrawnStopsNothingElseAndTheReviewSaysSo(t *testing.T) {
	refused := &surfacev1.NotPermitted{Message: "403"}
	for name, tc := range map[string]struct {
		second, edit, record error
		want                 *surfacev1.CouldNotPublish
	}{
		"refused": {nil, nil, nil,
			&surfacev1.CouldNotPublish{Message: "dismissing Panel's earlier reviews: 403", Published: true}},
		"another may be tried again": {&surfacev1.CouldNotRead{Message: "502", Retryable: true}, nil, nil,
			&surfacev1.CouldNotPublish{Message: "dismissing Panel's earlier reviews: 403; 502", Published: true, Retryable: true}},
		"the review cannot say so": {nil, &surfacev1.CouldNotRead{Message: "422"}, nil,
			&surfacev1.CouldNotPublish{Message: "dismissing Panel's earlier reviews: 403; 422", Published: true}},
		"the record fails too": {nil, nil, &surfacev1.CouldNotRead{Message: "502", Retryable: true},
			&surfacev1.CouldNotPublish{Message: "dismissing Panel's earlier reviews: 403; keeping Panel's record of the review: 502", Published: true, Retryable: true}},
	} {
		t.Run(name, func(t *testing.T) {
			a, host, _ := published(t)
			host.EXPECT().OwnReviews(ctx, 42).Return(standing, nil).Once()
			host.EXPECT().Diff(ctx, 42).Return(nil, nil).Once()
			host.EXPECT().Review(ctx, 42, head, github.CommentReview, mock.Anything, mock.Anything).Return(7, nil).Once()
			host.EXPECT().Dismiss(ctx, 42, int64(4), withdrawals[request]).Return(refused).Once()
			host.EXPECT().Dismiss(ctx, 42, int64(6), withdrawals[request]).Return(tc.second).Once()
			host.EXPECT().EditReview(ctx, 42, int64(7), mock.MatchedBy(func(body string) bool {
				return strings.HasPrefix(body, leftStanding(request)+"\n\n# ") && strings.HasSuffix(body, markerOf("k1"))
			})).Return(tc.edit).Once()
			host.EXPECT().CreateCheckRun(ctx, mock.Anything).Return(tc.record).Once()
			params := acting(surfacev1.ActionsRequestChangesWithdraw)
			params.Record = recorded("1.aa").Record

			_, err := a.Publish(ctx, params)

			assert.Equal(t, tc.want, err)
		})
	}
}

func TestPublish_ARetryDoesNotSayTwiceThatARequestIsLeftStanding(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{
		{ID: 6, RequestsChanges: true}, {ID: 7, Body: leftStanding(request) + "\n\nFine.\n" + markerOf("k1")},
	}, nil).Once()
	host.EXPECT().Dismiss(ctx, 42, int64(6), withdrawals[request]).Return(&surfacev1.NotPermitted{Message: "403"}).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Once()

	_, err := a.Publish(ctx, acting(surfacev1.ActionsRequestChangesWithdraw))

	assert.ErrorContains(t, err, "403")
}

func TestPublish_AnApprovableReviewApprovesAndLeavesAnEarlierApprovalAlone(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 4, Head: head, Approves: true}, {ID: 6, RequestsChanges: true}}, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Twice()
	host.EXPECT().Diff(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().Review(ctx, 42, head, github.ApproveReview, mock.Anything, mock.Anything).Return(7, nil).Once()
	host.EXPECT().Dismiss(ctx, 42, int64(6), withdrawals[request]).Return(nil).Once()
	params := acting(surfacev1.ActionsRequestChangesWithdraw)
	params.Actions.Approve = true

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

// Withdrawn whatever becomes of the request for changes, and also where an
// approval no longer counts and so is not declared.
func TestPublish_EveryStandingApprovalIsWithdrawnOnceAReviewThatDoesNotApproveIsOut(t *testing.T) {
	for request, event := range map[surfacev1.ActionsRequestChanges]github.ReviewEvent{
		surfacev1.ActionsRequestChangesSet:      github.RequestChangesReview,
		surfacev1.ActionsRequestChangesWithdraw: github.CommentReview,
		surfacev1.ActionsRequestChangesLeave:    github.CommentReview,
	} {
		t.Run(string(request), func(t *testing.T) {
			a, host := initialized(t, github.Access{})
			host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 4, Approves: true}, {ID: 5}, {ID: 6, Approves: true}}, nil).Once()
			host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Twice()
			host.EXPECT().Diff(ctx, 42).Return(nil, nil).Once()
			review := host.EXPECT().Review(ctx, 42, head, event, mock.Anything, mock.Anything).Return(7, nil).Once()
			for _, id := range []int64{4, 6} {
				host.EXPECT().Dismiss(ctx, 42, id, "Panel's latest review does not approve this change.").Return(nil).Once().NotBefore(review)
			}

			_, err := a.Publish(ctx, acting(request))

			require.NoError(t, err)
		})
	}
}

func TestPublish_AReviewSaysOnceOfEachKindThatItIsLeftStanding(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{
		{ID: 4, Approves: true}, {ID: 5, Approves: true}, {ID: 6, RequestsChanges: true}, {ID: 7, Body: "Fine.\n" + markerOf("k1")},
	}, nil).Once()
	host.EXPECT().Dismiss(ctx, 42, mock.Anything, mock.Anything).Return(&surfacev1.NotPermitted{Message: "403"}).Times(3)
	host.EXPECT().EditReview(ctx, 42, int64(7), leftStanding(approval)+"\n\n"+leftStanding(request)+"\n\nFine.\n"+markerOf("k1")).Return(nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Once()

	_, err := a.Publish(ctx, acting(surfacev1.ActionsRequestChangesWithdraw))

	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "dismissing Panel's earlier reviews: 403; 403; 403", Published: true}, err)
}
