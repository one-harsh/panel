package adapter

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	set      = surfacev1.ActionsRequestChangesSet
	withdraw = surfacev1.ActionsRequestChangesWithdraw
	leave    = surfacev1.ActionsRequestChangesLeave
)

func starting(t *testing.T, mr gitlab.MergeRequest, role int) (*Adapter, *MockHost) {
	t.Helper()
	host := NewMockHost(t)
	host.EXPECT().MergeRequest(ctx, shop, 42).Return(mr, nil).Once()
	host.EXPECT().Scopes(ctx).Return([]string{gitlab.ScopeAPI}, nil).Once()
	host.EXPECT().User(ctx).Return(panel, nil).Once()
	host.EXPECT().Role(ctx, "7", panel).Return(role, nil).Once()
	return New(host, io.Discard, Options{}), host
}

func TestInitialize_PanelActsOnlyWhereItAffectsMerging(t *testing.T) {
	own := mr
	own.Author = panel
	const unread, blocks, allows, unknown, refused = "", "blocks", "allows", "unknown", "refused"
	for name, tc := range map[string]struct {
		mr        gitlab.MergeRequest
		role      int
		approvals *gitlab.Approvals
		requests  string
		approve   bool
		request   bool
	}{
		"both count":                      {mr, gitlab.Developer, &gitlab.Approvals{Required: 1, MayGive: true}, blocks, true, true},
		"it has already approved":         {mr, gitlab.Developer, &gitlab.Approvals{Required: 1, Given: true}, blocks, true, true},
		"no approval is required":         {mr, gitlab.Developer, &gitlab.Approvals{MayGive: true}, blocks, false, true},
		"a plan where neither counts":     {mr, gitlab.Developer, &gitlab.Approvals{MayGive: true}, allows, false, false},
		"approving needs a password":      {mr, gitlab.Developer, &gitlab.Approvals{Required: 1, MayGive: true, NeedsPassword: true}, blocks, false, true},
		"it may not ask if one blocks":    {mr, gitlab.Developer, &gitlab.Approvals{Required: 1, MayGive: true}, refused, true, false},
		"GitLab doesn't say if it blocks": {mr, gitlab.Developer, &gitlab.Approvals{Required: 1, MayGive: true}, unknown, true, false},
		"it may not approve":              {mr, gitlab.Developer, &gitlab.Approvals{Required: 1}, unread, false, false},
		"less than a developer":           {mr, gitlab.Developer - 1, nil, unread, false, false},
		"a merge request of its own":      {own, gitlab.Developer, nil, unread, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := starting(t, tc.mr, tc.role)
			if tc.approvals != nil {
				host.EXPECT().Approvals(ctx, "7", 42).Return(*tc.approvals, nil).Once()
			}
			if tc.requests != unread {
				var failed error
				switch tc.requests {
				case unknown:
					failed = &surfacev1.CouldNotRead{Message: "Field 'mergeabilityChecks' doesn't exist"}
				case refused:
					failed = &surfacev1.NotPermitted{Message: "403 insufficient_scope"}
				}
				host.EXPECT().ChangeRequestsBlock(ctx, shop, 42).Return(tc.requests == blocks, failed).Once()
			}

			got, err := a.Initialize(ctx, asked)

			require.NoError(t, err)
			assert.Equal(t, tc.approve, *got.Capabilities.Actions.Approve)
			assert.Equal(t, tc.request, *got.Capabilities.Actions.RequestChanges)
		})
	}
}

func TestInitialize_ApprovalsThatCannotBeReadEndTheSessionOnlyIfTryingAgainCanHelp(t *testing.T) {
	for _, tc := range []struct {
		failure error
		ends    bool
	}{{&surfacev1.NotPermitted{Message: "403 insufficient_scope"}, false}, {down, true}} {
		a, host := starting(t, mr, gitlab.Developer)
		host.EXPECT().Approvals(ctx, "7", 42).Return(gitlab.Approvals{}, tc.failure).Once()

		_, err := a.Initialize(ctx, asked)

		assert.Equal(t, tc.ends, err != nil, tc.failure)
	}
}

func TestInitialize_AReadOfWhatBlocksThatMayWorkNextTimeEndsTheSession(t *testing.T) {
	a, host := starting(t, mr, gitlab.Developer)
	host.EXPECT().Approvals(ctx, "7", 42).Return(gitlab.Approvals{Required: 1, MayGive: true}, nil).Once()
	host.EXPECT().ChangeRequestsBlock(ctx, shop, 42).Return(false, down).Once()

	_, err := a.Initialize(ctx, asked)

	require.Error(t, err)
}

// An earlier attempt posted the review, so only acting on it is left. The merge
// request is from a fork, so there is no check to set.
func acting(t *testing.T, approved, approve bool, request surfacev1.ActionsRequestChanges) (*Adapter, *MockHost, surfacev1.PublishParams) {
	t.Helper()
	fork := mr
	fork.FromFork = true
	a, host := starting(t, fork, gitlab.Developer)
	host.EXPECT().Approvals(ctx, "7", 42).Return(gitlab.Approvals{Required: 1, MayGive: !approved, Given: approved}, nil).Once()
	host.EXPECT().ChangeRequestsBlock(ctx, shop, 42).Return(true, nil).Once()
	_, err := a.Initialize(ctx, asked)
	require.NoError(t, err)
	params := publishing("Fine.")
	params.Actions = surfacev1.Actions{Approve: approve, RequestChanges: request, Check: surfacev1.ActionsCheckNone}
	discussing(host, summaryFor(t, a, params))
	return a, host, params
}

func TestPublish_AnApprovalStandsOnlyWhileTheVerdictCallsForIt(t *testing.T) {
	for name, tc := range map[string]struct{ before, now, approve bool }{
		"approvable":                               {false, false, true},
		"approvable still":                         {true, true, true},
		"approvable, after GitLab removed it":      {true, false, true},
		"no longer approvable":                     {true, true, false},
		"no longer approvable, and already lifted": {true, false, false},
		"never approved":                           {false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, host, params := acting(t, tc.before, tc.approve, leave)
			if tc.before || tc.approve {
				host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
				host.EXPECT().Approvals(ctx, "7", 42).Return(gitlab.Approvals{Given: tc.now}, nil).Once()
			}
			switch {
			case tc.approve && !tc.now:
				host.EXPECT().Approve(ctx, "7", 42, head).Return(nil).Once()
			case !tc.approve && tc.now:
				host.EXPECT().WithdrawApproval(ctx, "7", 42).Return(nil).Once()
			}

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

func TestPublish_ChangesAreRequestedOnceAndWithdrawnWhenNoLongerCalledFor(t *testing.T) {
	for name, tc := range map[string]struct {
		request  surfacev1.ActionsRequestChanges
		standing bool
	}{
		"blocked":           {set, false},
		"blocked still":     {set, true},
		"no longer blocked": {withdraw, true},
		"never blocked":     {withdraw, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, host, params := acting(t, false, false, tc.request)
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			host.EXPECT().HasRequestedChanges(ctx, shop, 42, panel).Return(tc.standing, nil).Once()
			switch {
			case tc.request == set && !tc.standing:
				host.EXPECT().RequestChanges(ctx, shop, 42).Return(nil).Once()
			case tc.request == withdraw && tc.standing:
				host.EXPECT().WithdrawChangeRequest(ctx, shop, 42).Return(nil).Once()
			}

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

func TestPublish_ACommitItDidNotReviewIsNeitherApprovedNorBlocked(t *testing.T) {
	for name, actions := range map[string]surfacev1.Actions{
		"approvable": {Approve: true, RequestChanges: leave},
		"blocked":    {RequestChanges: set},
	} {
		t.Run(name, func(t *testing.T) {
			a, host, params := acting(t, false, actions.Approve, actions.RequestChanges)
			since := mr
			since.Head = moved
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(since, nil).Once()

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

func TestPublish_WhatNoLongerStandsIsWithdrawnThoughTheMergeRequestMoved(t *testing.T) {
	a, host, params := acting(t, true, false, withdraw)
	since := mr
	since.Head = moved
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(since, nil).Once()
	host.EXPECT().HasRequestedChanges(ctx, shop, 42, panel).Return(true, nil).Once()
	host.EXPECT().WithdrawChangeRequest(ctx, shop, 42).Return(nil).Once()
	host.EXPECT().Approvals(ctx, "7", 42).Return(gitlab.Approvals{Given: true}, nil).Once()
	host.EXPECT().WithdrawApproval(ctx, "7", 42).Return(nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_AnActionThatFailsIsReportedAndKeepsNoOtherBack(t *testing.T) {
	for _, tc := range []struct {
		failure   error
		says      string
		retryable bool
	}{{down, "down", true}, {&surfacev1.NotPermitted{Message: "403 Forbidden"}, "403 Forbidden", false}} {
		a, host, params := acting(t, true, false, set)
		host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
		host.EXPECT().Approvals(ctx, "7", 42).Return(gitlab.Approvals{Given: true}, nil).Once()
		host.EXPECT().WithdrawApproval(ctx, "7", 42).Return(tc.failure).Once()
		host.EXPECT().HasRequestedChanges(ctx, shop, 42, panel).Return(false, nil).Once()
		host.EXPECT().RequestChanges(ctx, shop, 42).Return(nil).Once()

		_, err := a.Publish(ctx, params)

		var failed *surfacev1.CouldNotPublish
		require.ErrorAs(t, err, &failed)
		assert.True(t, failed.Published)
		assert.Equal(t, tc.retryable, failed.Retryable)
		assert.Contains(t, failed.Message, tc.says)
	}
}

func TestPublish_ActionsThatFailTogetherAreTriedAgainIfOneMayWork(t *testing.T) {
	a, host, params := acting(t, true, false, set)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().HasRequestedChanges(ctx, shop, 42, panel).Return(false, nil).Once()
	host.EXPECT().RequestChanges(ctx, shop, 42).Return(&surfacev1.NotPermitted{Message: "403 Forbidden"}).Once()
	host.EXPECT().Approvals(ctx, "7", 42).Return(gitlab.Approvals{Given: true}, nil).Once()
	host.EXPECT().WithdrawApproval(ctx, "7", 42).Return(down).Once()

	_, err := a.Publish(ctx, params)

	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.True(t, failed.Retryable)
	assert.Contains(t, failed.Message, "403 Forbidden")
	assert.Contains(t, failed.Message, "down")
}

func TestPublish_NothingIsChangedWhenWhatStandsCannotBeRead(t *testing.T) {
	a, host, params := acting(t, true, false, set)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().HasRequestedChanges(ctx, shop, 42, panel).Return(false, down).Once()
	host.EXPECT().Approvals(ctx, "7", 42).Return(gitlab.Approvals{}, down).Once()

	_, err := a.Publish(ctx, params)

	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.True(t, failed.Published)
	assert.True(t, failed.Retryable)
}
