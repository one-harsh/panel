package adapter

import (
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	head      = surfacev1.Revision("9f2c0000000000000000000000000000000000aa")
	moved     = surfacev1.Revision("c0ffee00000000000000000000000000000000aa")
	mergeBase = surfacev1.Revision("41ab000000000000000000000000000000000000")
	shop      = "acme/tools/shop"
	panel     = int64(900)
)

var (
	ctx    = context.Background()
	ann    = gitlab.Account{ID: 6, Username: "ann"}
	asked  = surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: shop, Change: "42"}
	change = surfacev1.Change{Repository: shop, Head: head, Target: "main", MergeBase: mergeBase}
	mr     = gitlab.MergeRequest{Open: true, Head: head, Target: "main", Description: "Round every amount.", Project: "7", Web: "https://gitlab.example.test/acme/tools/shop", Author: ann.ID}
)

func initialized(t *testing.T) (*Adapter, *MockHost) {
	t.Helper()
	return initializedAs(t, gitlab.Planner-1, Options{})
}

func initializedAs(t *testing.T, role int, options Options) (*Adapter, *MockHost) {
	t.Helper()
	host := NewMockHost(t)
	host.EXPECT().MergeRequest(ctx, shop, 42).Return(mr, nil).Once()
	host.EXPECT().Scopes(ctx).Return([]string{gitlab.ScopeAPI}, nil).Once()
	host.EXPECT().User(ctx).Return(panel, nil).Once()
	host.EXPECT().Role(ctx, "7", panel).Return(role, nil).Once()
	if role >= gitlab.Developer {
		host.EXPECT().Approvals(ctx, "7", 42).Return(gitlab.Approvals{}, nil).Once()
	}
	a := New(host, io.Discard, options)
	_, err := a.Initialize(ctx, asked)
	require.NoError(t, err)
	return a, host
}

func TestInitialize_NoSharedVersionReachesNoHost(t *testing.T) {
	params := asked
	params.Versions = []surfacev1.Version{"2.0"}

	_, err := New(NewMockHost(t), io.Discard, Options{}).Initialize(ctx, params)

	var none *surfacev1.NoSharedVersion
	assert.ErrorAs(t, err, &none)
}

func TestInitialize_WhatGitLabCannotNameIsNotThisAdapters(t *testing.T) {
	for _, params := range []surfacev1.InitializeParams{
		{Repository: "shop", Change: "42"},
		{Repository: "7", Change: "42"},
		{Repository: "/acme/shop", Change: "42"},
		{Repository: "acme/", Change: "42"},
		{Repository: "acme//shop", Change: "42"},
		{Repository: "acme/../shop", Change: "42"},
		{Repository: "acme/.", Change: "42"},
		{Repository: "acme/shop?private_token=x", Change: "42"},
		{Repository: "acme/shop%2F..", Change: "42"},
		{Repository: "acme/shop\n", Change: "42"},
		{Repository: "https://gitlab.com/acme/shop", Change: "42"},
		{Repository: "acme/shop", Change: "!42"},
		{Repository: "acme/shop", Change: "0"},
		{Repository: "acme/shop", Change: "-4"},
		{Repository: "acme/shop", Change: "042"},
	} {
		params.Versions = asked.Versions

		_, err := New(NewMockHost(t), io.Discard, Options{}).Initialize(ctx, params)

		var unknown *surfacev1.NotThisAdapters
		assert.ErrorAs(t, err, &unknown, "%+v", params)
	}
}

func TestInitialize_AProjectSitsUnderAnyNumberOfGroups(t *testing.T) {
	for _, path := range []string{"acme/shop", "acme/tools/shop", "a/b/c/d/e.f/web-app_v2"} {
		host := NewMockHost(t)
		host.EXPECT().MergeRequest(ctx, path, 42).Return(mr, nil).Once()
		host.EXPECT().Scopes(ctx).Return([]string{gitlab.ScopeAPI}, nil).Once()
		host.EXPECT().User(ctx).Return(panel, nil).Once()
		host.EXPECT().Role(ctx, "7", panel).Return(gitlab.Planner, nil).Once()
		params := asked
		params.Repository = path

		_, err := New(host, io.Discard, Options{}).Initialize(ctx, params)

		assert.NoError(t, err, path)
	}
}

func TestInitialize_TheHostsAnswerIsPassedOn(t *testing.T) {
	for name, failure := range map[string]error{
		"unknown":        &surfacev1.NotThisAdapters{Message: "404"},
		"not permitted":  &surfacev1.NotPermitted{Message: "403"},
		"could not read": &surfacev1.CouldNotRead{Message: "down", Retryable: true},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			host.EXPECT().MergeRequest(ctx, shop, 42).Return(gitlab.MergeRequest{}, failure).Once()

			_, err := New(host, io.Discard, Options{}).Initialize(ctx, asked)

			assert.Same(t, failure, err)
		})
	}
}

func TestReadChange_IsTheChangeAsReadFromTheProjectFoundAtInitialize(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().Comments(ctx, "7", 42, head).Return(nil, nil).Once()

	got, err := a.ReadChange(ctx)

	require.NoError(t, err)
	assert.Equal(t, surfacev1.ReadChangeResult{Change: change, Description: "Round every amount."}, got)
}

func TestReads_AnyFailureIsAFailedReadNeverAnAnswer(t *testing.T) {
	calls := map[string]func(a *Adapter) error{
		"read_change": func(a *Adapter) error { _, err := a.ReadChange(ctx); return err },
		"still_stands": func(a *Adapter) error {
			_, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			gone := &surfacev1.NotThisAdapters{Message: "404"}
			a, host := initialized(t)
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(gitlab.MergeRequest{}, gone).Once()
			var failed *surfacev1.CouldNotRead
			require.ErrorAs(t, call(a), &failed)
			assert.Equal(t, &surfacev1.CouldNotRead{Message: "404"}, failed)

			a, host = initialized(t)
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			host.EXPECT().MergeBase(ctx, "7", "main", head).Return("", gone).Once()
			failed = nil
			require.ErrorAs(t, call(a), &failed)

			for _, failure := range []error{&surfacev1.NotPermitted{Message: "403"}, &surfacev1.CouldNotRead{Message: "down", Retryable: true}} {
				a, host = initialized(t)
				host.EXPECT().MergeRequest(ctx, "7", 42).Return(gitlab.MergeRequest{}, failure).Once()
				assert.Same(t, failure, call(a))
			}
		})
	}
}

func TestStillStands_TheChangeAsReviewedStands(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Once()

	got, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: change})

	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: true, Now: &change}, got)
}

func TestStillStands_AChangeThatMovedDoesNotStandAndSaysWhereItIs(t *testing.T) {
	pushed, retargeted := mr, mr
	pushed.Head = moved
	retargeted.Target = "release"
	for name, tc := range map[string]struct {
		now  gitlab.MergeRequest
		base surfacev1.Revision
	}{
		"a push":           {pushed, mergeBase},
		"a new merge base": {mr, moved},
		"another target":   {retargeted, mergeBase},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(tc.now, nil).Once()
			host.EXPECT().MergeBase(ctx, "7", tc.now.Target, tc.now.Head).Return(tc.base, nil).Once()

			got, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: change})

			require.NoError(t, err)
			assert.False(t, got.Stands)
			assert.Equal(t, &surfacev1.Change{Repository: shop, Head: tc.now.Head, Target: tc.now.Target, MergeBase: tc.base}, got.Now)
		})
	}
}

func TestStillStands_AMergeRequestNoLongerOpenDoesNotStandAndHasNoNow(t *testing.T) {
	a, host := initialized(t)
	closed := mr
	closed.Open = false
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(closed, nil).Once()

	got, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: change})

	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: false}, got)
}

func TestStillStands_AChangeInAnotherProjectDoesNotStand(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Once()
	other := change
	other.Repository = "acme/ledger"

	got, err := a.StillStands(ctx, surfacev1.StillStandsParams{Change: other})

	require.NoError(t, err)
	assert.False(t, got.Stands)
}

func TestInitialize_AUserGitLabDoesNotNameIsAFailedRead(t *testing.T) {
	host := NewMockHost(t)
	host.EXPECT().MergeRequest(ctx, shop, 42).Return(mr, nil).Once()
	host.EXPECT().Scopes(ctx).Return([]string{gitlab.ScopeAPI}, nil).Once()
	host.EXPECT().User(ctx).Return(0, &surfacev1.NotThisAdapters{Message: "404"}).Once()

	_, err := New(host, io.Discard, Options{}).Initialize(ctx, asked)

	assert.Equal(t, &surfacev1.CouldNotRead{Message: "404"}, err)
}
