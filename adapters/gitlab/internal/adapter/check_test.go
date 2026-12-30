package adapter

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

var pipeline = gitlab.Pipeline{ID: 31, Commit: head}

// An earlier attempt posted the review, so only its check is left to set.
func checking(t *testing.T, check surfacev1.ActionsCheck, outcome surfacev1.Outcome) (*Adapter, *MockHost, surfacev1.PublishParams) {
	t.Helper()
	a, host := initializedAs(t, gitlab.Developer, Options{})
	params := publishing("Fine.")
	params.Actions.Check, params.Review.Verdict.Outcome = check, outcome
	discussing(host, summaryFor(t, a, params))
	return a, host, params
}

func TestInitialize_ACheckIsOfferedOnlyWhereItCouldBeSetAndCount(t *testing.T) {
	fork := mr
	fork.FromFork = true
	for name, tc := range map[string]struct {
		mr      gitlab.MergeRequest
		role    int
		offered bool
	}{
		"a developer":                 {mr, gitlab.Developer, true},
		"less than a developer":       {mr, gitlab.Developer - 1, false},
		"a merge request from a fork": {fork, gitlab.Developer, false},
	} {
		host := NewMockHost(t)
		host.EXPECT().MergeRequest(ctx, shop, 42).Return(tc.mr, nil).Once()
		host.EXPECT().Scopes(ctx).Return([]string{gitlab.ScopeAPI}, nil).Once()
		host.EXPECT().User(ctx).Return(panel, nil).Once()
		host.EXPECT().Role(ctx, "7", panel).Return(tc.role, nil).Once()

		got, err := New(host, io.Discard, Options{}).Initialize(ctx, asked)

		require.NoError(t, err, name)
		var want *surfacev1.CapabilitiesActions
		if tc.offered {
			yes := true
			want = &surfacev1.CapabilitiesActions{Check: &yes}
		}
		assert.Equal(t, want, got.Capabilities.Actions, name)
	}
}

func TestPublish_TheCheckSaysWhatTheVerdictCallsFor(t *testing.T) {
	const failed, passed = gitlab.StatusFailed, gitlab.StatusSuccess
	const fails, passes, none = surfacev1.ActionsCheckFailure, surfacev1.ActionsCheckSuccess, surfacev1.ActionsCheckNone
	const blocked, approvable, person = surfacev1.OutcomeBlocked, surfacev1.OutcomeApprovableClean, surfacev1.OutcomeNeedsAPerson
	for name, tc := range map[string]struct {
		check   surfacev1.ActionsCheck
		outcome surfacev1.Outcome
		shown   gitlab.Status
		set     string
		said    string
	}{
		"blocked":                               {fails, blocked, gitlab.Status{}, failed, "Blocked"},
		"approvable":                            {passes, approvable, gitlab.Status{}, passed, "Approvable"},
		"blocked still":                         {fails, blocked, gitlab.Status{State: failed, By: panel}, "", ""},
		"no longer blocked":                     {passes, approvable, gitlab.Status{State: failed, By: panel}, passed, "Approvable"},
		"blocked, though someone set it passed": {fails, blocked, gitlab.Status{State: passed, By: ann.ID}, failed, "Blocked"},
		"a person decides":                      {none, person, gitlab.Status{}, "", ""},
		"a person decides after a failure":      {none, person, gitlab.Status{State: failed, By: panel}, passed, "Needs a person"},
		"another account's failure":             {none, person, gitlab.Status{State: failed, By: ann.ID}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			a, host, params := checking(t, tc.check, tc.outcome)
			at := mr
			at.Pipeline = pipeline
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(at, nil).Once()
			host.EXPECT().Status(ctx, "7", "Panel", pipeline).Return(tc.shown, nil).Once()
			if tc.set != "" {
				host.EXPECT().SetStatus(ctx, "7", "Panel", pipeline, tc.set, tc.said, mr.Web+"/-/merge_requests/42#note_400").Return(nil).Once()
			}

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

func TestPublish_ACheckIsNotSetOnceTheMergeRequestMoved(t *testing.T) {
	a, host, params := checking(t, surfacev1.ActionsCheckFailure, surfacev1.OutcomeBlocked)
	since := mr
	since.Head = moved
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(since, nil).Once()

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
}

func TestPublish_ACheckThatCannotBeSetIsAnActionThatFailed(t *testing.T) {
	a, host, params := checking(t, surfacev1.ActionsCheckFailure, surfacev1.OutcomeBlocked)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().Status(ctx, "7", "Panel", mr.Pipeline).Return(gitlab.Status{}, nil).Once()
	host.EXPECT().SetStatus(ctx, "7", "Panel", mr.Pipeline, gitlab.StatusFailed, "Blocked", mr.Web+"/-/merge_requests/42#note_400").
		Return(&surfacev1.NotPermitted{Message: "403 Forbidden"}).Once()

	_, err := a.Publish(ctx, params)

	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.True(t, failed.Published)
	assert.Contains(t, failed.Message, "403 Forbidden")
}

// A fine-grained token can lack the permission. A review that sets no check does
// not fail over it.
func TestPublish_StatusesTheTokenMayNotReadFailOnlyAReviewThatSetsACheck(t *testing.T) {
	for check, fails := range map[surfacev1.ActionsCheck]bool{surfacev1.ActionsCheckNone: false, surfacev1.ActionsCheckFailure: true} {
		a, host, params := checking(t, check, surfacev1.OutcomeBlocked)
		host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
		host.EXPECT().Status(ctx, "7", "Panel", mr.Pipeline).Return(gitlab.Status{}, &surfacev1.NotPermitted{Message: "403 Forbidden"}).Once()

		_, err := a.Publish(ctx, params)

		assert.Equal(t, fails, err != nil, check)
	}
}
