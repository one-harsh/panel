package adapter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestInitialize_ATokenThatCannotPostStopsTheReview(t *testing.T) {
	for name, tc := range map[string]struct {
		scopes  []string
		failure error
		want    error
	}{
		"it can only read": {[]string{"read_api", "read_user"}, nil,
			&surfacev1.NotPermitted{Message: "the token needs the api scope to post a review, and it has only: read_api, read_user"}},
		"GitLab could not say":     {nil, &surfacev1.CouldNotRead{Message: "down", Retryable: true}, &surfacev1.CouldNotRead{Message: "down", Retryable: true}},
		"GitLab has no such token": {nil, &surfacev1.NotThisAdapters{Message: "404"}, &surfacev1.CouldNotRead{Message: "404"}},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			host.EXPECT().MergeRequest(ctx, shop, 42).Return(mr, nil).Once()
			host.EXPECT().Scopes(ctx).Return(tc.scopes, tc.failure).Once()

			_, err := New(host, &strings.Builder{}, Options{}).Initialize(ctx, asked)

			assert.Equal(t, tc.want, err)
		})
	}
}

func TestInitialize_AFineGrainedTokenIsLetThroughAndSaidToBeUnchecked(t *testing.T) {
	for name, tc := range map[string]struct {
		scopes  []string
		failure error
	}{
		"it says so":                     {[]string{gitlab.ScopeGranular}, nil},
		"it may not read its own scopes": {nil, &surfacev1.NotPermitted{Message: "403"}},
	} {
		t.Run(name, func(t *testing.T) {
			host := NewMockHost(t)
			host.EXPECT().MergeRequest(ctx, shop, 42).Return(mr, nil).Once()
			host.EXPECT().Scopes(ctx).Return(tc.scopes, tc.failure).Once()
			host.EXPECT().User(ctx).Return(panel, nil).Once()
			host.EXPECT().Role(ctx, "7", panel).Return(gitlab.Planner, nil).Once()
			var log strings.Builder

			_, err := New(host, &log, Options{}).Initialize(ctx, asked)

			require.NoError(t, err)
			assert.Contains(t, log.String(), "its permissions were not checked")
		})
	}
}
