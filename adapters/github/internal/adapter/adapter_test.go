package adapter

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	head      = surfacev1.Revision("9f2c0000000000000000000000000000000000aa")
	moved     = surfacev1.Revision("c0ffee00000000000000000000000000000000aa")
	mergeBase = surfacev1.Revision("41ab000000000000000000000000000000000000")
)

var (
	ctx    = context.Background()
	asked  = surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/shop", Change: "42"}
	change = surfacev1.Change{Repository: "acme/shop", Head: head, Target: "main", MergeBase: mergeBase}
	pr     = github.PullRequest{Open: true, Head: head, Target: "main", Description: "Round every amount.", Web: "https://github.com/acme/shop"}
)

func yes() *bool { v := true; return &v }

func initialized(t *testing.T, access github.Access) (*Adapter, *MockHost) {
	t.Helper()
	access.Request = true
	host := NewMockHost(t)
	host.EXPECT().Open(ctx, "acme", "shop").Return(access, nil).Once()
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().TargetRules(ctx, pr).Return(github.TargetRules{RequirePullRequest: true, RequireApproval: true, AllowDismissing: true}, nil).Once()
	a := New(host, io.Discard)
	_, err := a.Initialize(ctx, asked)
	require.NoError(t, err)
	return a, host
}

func TestInitialize_DeclaresWhatTheInstallationAllowsAndNothingItCannotPublish(t *testing.T) {
	for name, tc := range map[string]struct {
		access  github.Access
		reads   surfacev1.CapabilitiesReads
		react   *bool
		record  *bool
		resolve *bool
	}{
		"everything granted": {github.Access{Issues: true, React: true, Checks: true, Record: true, Resolve: true, Request: true}, surfacev1.CapabilitiesReads{Issues: yes(), Discussion: yes(), Checks: yes()}, yes(), yes(), yes()},
		"no issues":          {github.Access{Checks: true, Record: true}, surfacev1.CapabilitiesReads{Discussion: yes(), Checks: yes()}, nil, yes(), nil},
		"no checks":          {github.Access{Issues: true}, surfacev1.CapabilitiesReads{Issues: yes(), Discussion: yes()}, nil, nil, nil},
		"neither":            {github.Access{}, surfacev1.CapabilitiesReads{Discussion: yes()}, nil, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			host.EXPECT().Open(ctx, "acme", "shop").Return(tc.access, nil).Once()
			host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
			if tc.access.Request {
				host.EXPECT().TargetRules(ctx, pr).Return(github.TargetRules{RequirePullRequest: true, RequireApproval: true, AllowDismissing: true}, nil).Once()
			}

			got, err := New(host, io.Discard).Initialize(ctx, asked)

			require.NoError(t, err)
			assert.Equal(t, surfacev1.Version1, got.Version)
			assert.Equal(t, surfacev1.Capabilities{Reads: &tc.reads, Threads: &surfacev1.CapabilitiesThreads{Lines: yes(), Replies: yes(), Resolving: tc.resolve},
				Actions: &surfacev1.CapabilitiesActions{Approve: &tc.access.Request, RequestChanges: &tc.access.Request, Check: &tc.access.Record}, PreviousReview: tc.record, Acknowledge: tc.react, Record: tc.record, Conversation: yes()}, got.Capabilities)
		})
	}
}

func TestInitialize_PicksTheHighestVersionShared(t *testing.T) {
	for _, tc := range []struct {
		offered []surfacev1.Version
		want    surfacev1.Version
	}{
		{[]surfacev1.Version{"1.0-draft"}, "1.0-draft"},
		{[]surfacev1.Version{"2.0", "1.0-draft"}, "1.0-draft"},
	} {
		host := NewMockHost(t)
		host.EXPECT().Open(ctx, "acme", "shop").Return(github.Access{}, nil).Once()
		host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()

		got, err := New(host, io.Discard).Initialize(ctx, surfacev1.InitializeParams{Versions: tc.offered, Repository: "acme/shop", Change: "42"})

		require.NoError(t, err)
		assert.Equal(t, tc.want, got.Version)
	}
}

func TestInitialize_NoSharedVersionReachesNoHost(t *testing.T) {
	_, err := New(NewMockHost(t), io.Discard).Initialize(ctx, surfacev1.InitializeParams{Versions: []surfacev1.Version{"2.0"}, Repository: "acme/shop", Change: "42"})

	var none *surfacev1.NoSharedVersion
	assert.ErrorAs(t, err, &none)
}

func TestInitialize_WhatGitHubCannotNameIsNotThisAdapters(t *testing.T) {
	for _, params := range []surfacev1.InitializeParams{
		{Repository: "shop", Change: "42"},
		{Repository: "/shop", Change: "42"},
		{Repository: "acme/", Change: "42"},
		{Repository: "acme/shop/extra", Change: "42"},
		{Repository: "acme/shop", Change: "main"},
		{Repository: "acme/shop", Change: "0"},
		{Repository: "acme/shop", Change: "-4"},
		{Repository: "acme/shop", Change: "042"},
		{Repository: "acme/shop", Change: "9f2c0000000000000000000000000000000000aa"},
	} {
		params.Versions = []surfacev1.Version{surfacev1.Version1}

		_, err := New(NewMockHost(t), io.Discard).Initialize(ctx, params)

		var unknown *surfacev1.NotThisAdapters
		assert.ErrorAs(t, err, &unknown, "%+v", params)
	}
}

func TestInitialize_TheHostsAnswerIsPassedOn(t *testing.T) {
	for name, failure := range map[string]error{
		"not installed":  &surfacev1.NotThisAdapters{Message: "not installed"},
		"not permitted":  &surfacev1.NotPermitted{Message: "cannot read pull_requests"},
		"could not read": &surfacev1.CouldNotRead{Message: "down", Retryable: true},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			host.EXPECT().Open(ctx, "acme", "shop").Return(github.Access{}, failure).Once()

			_, err := New(host, io.Discard).Initialize(ctx, asked)

			assert.Same(t, failure, err)
		})
	}
}

func TestInitialize_APullRequestGitHubDoesNotHoldIsNotThisAdapters(t *testing.T) {
	host := NewMockHost(t)
	host.EXPECT().Open(ctx, "acme", "shop").Return(github.Access{}, nil).Once()
	host.EXPECT().PullRequest(ctx, 42).Return(github.PullRequest{}, &surfacev1.NotThisAdapters{Message: "404"}).Once()

	_, err := New(host, io.Discard).Initialize(ctx, asked)

	var unknown *surfacev1.NotThisAdapters
	assert.ErrorAs(t, err, &unknown)
}

func TestReadChange_IsTheHeadAsReadWithEverythingDeclared(t *testing.T) {
	a, host := initialized(t, github.Access{Issues: true, Checks: true})
	discussion := []surfacev1.Comment{{ID: "IC_1", Author: "ada", Role: surfacev1.RoleAuthor, Body: "Ready.", At: time.Unix(0, 0)}}
	issues := []surfacev1.Issue{{Reference: "#12", Title: "Rounding", Body: "Amounts drift."}}
	checks := []surfacev1.Check{{Name: "build", State: surfacev1.CheckStateSuccess, Summary: "Built"}}
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().MergeBase(ctx, "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().ConversationMessages(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().PeoplesComments(ctx, pr, mock.Anything).Return(discussion, nil).Once()
	host.EXPECT().ClosingIssues(ctx, 42).Return(issues, nil).Once()
	host.EXPECT().Checks(ctx, head).Return(checks, nil).Once()

	got, err := a.ReadChange(ctx)

	require.NoError(t, err)
	assert.Equal(t, surfacev1.ReadChangeResult{
		Change: change, Description: "Round every amount.", Discussion: discussion, Issues: issues, Checks: checks,
	}, got)
}

func TestReadChange_ReadsNothingItDidNotDeclare(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().MergeBase(ctx, "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().ConversationMessages(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().PeoplesComments(ctx, pr, mock.Anything).Return(nil, nil).Once()

	got, err := a.ReadChange(ctx)

	require.NoError(t, err)
	assert.Nil(t, got.Issues)
	assert.Nil(t, got.Checks)
}

func TestReadChange_AnyFailedReadFailsItAsARead(t *testing.T) {
	gone := &surfacev1.NotThisAdapters{Message: "404"}
	refused := &surfacev1.NotPermitted{Message: "403"}
	for name, arrange := range map[string]func(host *MockHost){
		"the pull request": func(host *MockHost) {
			host.EXPECT().PullRequest(ctx, 42).Return(github.PullRequest{}, gone).Once()
		},
		"the merge base": func(host *MockHost) {
			host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
			host.EXPECT().MergeBase(ctx, "main", head).Return("", gone).Once()
		},
		"the conversation": func(host *MockHost) {
			host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
			host.EXPECT().MergeBase(ctx, "main", head).Return(mergeBase, nil).Once()
			host.EXPECT().ConversationMessages(ctx, 42).Return(nil, gone).Once()
		},
		"the discussion": func(host *MockHost) {
			host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
			host.EXPECT().MergeBase(ctx, "main", head).Return(mergeBase, nil).Once()
			host.EXPECT().ConversationMessages(ctx, 42).Return(nil, nil).Once()
			host.EXPECT().PeoplesComments(ctx, pr, mock.Anything).Return(nil, gone).Once()
		},
		"the issues": func(host *MockHost) {
			host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
			host.EXPECT().MergeBase(ctx, "main", head).Return(mergeBase, nil).Once()
			host.EXPECT().ConversationMessages(ctx, 42).Return(nil, nil).Once()
			host.EXPECT().PeoplesComments(ctx, pr, mock.Anything).Return(nil, nil).Once()
			host.EXPECT().ClosingIssues(ctx, 42).Return(nil, gone).Once()
		},
		"the checks": func(host *MockHost) {
			host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
			host.EXPECT().MergeBase(ctx, "main", head).Return(mergeBase, nil).Once()
			host.EXPECT().ConversationMessages(ctx, 42).Return(nil, nil).Once()
			host.EXPECT().PeoplesComments(ctx, pr, mock.Anything).Return(nil, nil).Once()
			host.EXPECT().ClosingIssues(ctx, 42).Return(nil, nil).Once()
			host.EXPECT().Checks(ctx, head).Return(nil, gone).Once()
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t, github.Access{Issues: true, Checks: true})
			arrange(host)

			_, err := a.ReadChange(ctx)

			var failed *surfacev1.CouldNotRead
			require.ErrorAs(t, err, &failed, "a pull request found at initialize is never unknown later")
			assert.Equal(t, "404", failed.Message)
		})
	}

	a, host := initialized(t, github.Access{})
	host.EXPECT().PullRequest(ctx, 42).Return(github.PullRequest{}, refused).Once()
	_, err := a.ReadChange(ctx)
	assert.Same(t, refused, err, "not permitted stays not permitted")
}

func TestStillStands_TheChangeAsReviewedStands(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().MergeBase(ctx, "main", head).Return(mergeBase, nil).Once()

	got, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: change})

	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: true, Now: &change}, got)
}

func TestStillStands_AChangeThatMovedDoesNotStandAndSaysWhereItIs(t *testing.T) {
	retargeted := pr
	retargeted.Target = "release"
	pushed := pr
	pushed.Head = moved
	for name, tc := range map[string]struct {
		now  github.PullRequest
		base surfacev1.Revision
	}{
		"a push":           {pushed, mergeBase},
		"a new merge base": {pr, moved},
		"another target":   {retargeted, mergeBase},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t, github.Access{})
			host.EXPECT().PullRequest(ctx, 42).Return(tc.now, nil).Once()
			host.EXPECT().MergeBase(ctx, tc.now.Target, tc.now.Head).Return(tc.base, nil).Once()

			got, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: change})

			require.NoError(t, err)
			assert.False(t, got.Stands)
			assert.Equal(t, &surfacev1.Change{Repository: "acme/shop", Head: tc.now.Head, Target: tc.now.Target, MergeBase: tc.base}, got.Now)
		})
	}
}

func TestStillStands_AChangeNoLongerHeldDoesNotStandAndHasNoNow(t *testing.T) {
	closed := pr
	closed.Open = false
	for name, arrange := range map[string]func(host *MockHost){
		"closed or its branch gone": func(host *MockHost) { host.EXPECT().PullRequest(ctx, 42).Return(closed, nil).Once() },
		"gone from GitHub": func(host *MockHost) {
			host.EXPECT().PullRequest(ctx, 42).Return(github.PullRequest{}, &surfacev1.NotThisAdapters{}).Once()
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t, github.Access{})
			arrange(host)

			got, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: change})

			require.NoError(t, err)
			assert.Equal(t, surfacev1.StillStandsResult{Stands: false}, got)
		})
	}
}

func TestStillStands_AChangeInAnotherRepositoryIsNotHeld(t *testing.T) {
	a, _ := initialized(t, github.Access{})
	other := change
	other.Repository = "acme/ledger"

	got, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: other})

	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: false}, got)
}

func TestStillStands_AFailedReadIsAnErrorNeverAnAnswer(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "down", Retryable: true}

	a, host := initialized(t, github.Access{})
	host.EXPECT().PullRequest(ctx, 42).Return(github.PullRequest{}, down).Once()
	_, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	assert.Same(t, down, err)

	a, host = initialized(t, github.Access{})
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().MergeBase(ctx, "main", head).Return("", &surfacev1.NotThisAdapters{Message: "404"}).Once()
	_, err = a.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	var failed *surfacev1.CouldNotRead
	assert.ErrorAs(t, err, &failed)
}
