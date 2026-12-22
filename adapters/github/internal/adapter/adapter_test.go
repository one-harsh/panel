package adapter

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

var (
	ctx   = context.Background()
	asked = surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/shop", Change: "42"}
)

func TestInitialize_DeclaresNothingBeyondTheCore(t *testing.T) {
	host := NewMockHost(t)
	host.EXPECT().Open(ctx, "acme", "shop").Return(github.Access{Issues: true, Checks: true}, nil).Once()

	got, err := New(host).Initialize(ctx, asked)

	require.NoError(t, err)
	assert.Equal(t, surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{}}, got)
}

func TestInitialize_NoSharedVersionReachesNoHost(t *testing.T) {
	_, err := New(NewMockHost(t)).Initialize(ctx, surfacev1.InitializeParams{Versions: []surfacev1.Version{"2.0"}, Repository: "acme/shop", Change: "42"})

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

		_, err := New(NewMockHost(t)).Initialize(ctx, params)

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

			_, err := New(host).Initialize(ctx, asked)

			assert.Same(t, failure, err)
		})
	}
}

func TestReadChange_AndStillStandsAreNotReadYetAndTryingAgainCannotHelp(t *testing.T) {
	a := New(NewMockHost(t))

	_, err := a.ReadChange(ctx)
	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, err, &failed)
	assert.False(t, failed.Retryable)

	_, err = a.StillStands(ctx, surfacev1.StillStandsParams{})
	require.ErrorAs(t, err, &failed)
	assert.False(t, failed.Retryable)
}

func TestPublish_MakesNothingVisibleAndSaysTryingAgainCannotHelp(t *testing.T) {
	_, err := New(NewMockHost(t)).Publish(ctx, surfacev1.PublishParams{Key: "k"})

	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.False(t, failed.Published)
	assert.False(t, surfacev1.Retryable(err))
}
