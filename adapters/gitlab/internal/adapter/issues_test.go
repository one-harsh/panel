package adapter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func issue(reference string) surfacev1.Issue {
	return surfacev1.Issue{Reference: reference, Title: "title of " + reference, Body: "body of " + reference}
}

func withRole(t *testing.T, role int, failure error) (surfacev1.InitializeResult, string, error) {
	t.Helper()
	host := NewMockHost(t)
	host.EXPECT().MergeRequest(ctx, shop, 42).Return(mr, nil).Once()
	host.EXPECT().Scopes(ctx).Return([]string{gitlab.ScopeAPI}, nil).Once()
	host.EXPECT().User(ctx).Return(panel, nil).Once()
	host.EXPECT().Role(ctx, "7", panel).Return(role, failure).Once()
	var log strings.Builder
	got, err := New(host, &log, Options{}).Initialize(ctx, asked)
	return got, log.String(), err
}

func reading(t *testing.T, options Options, restricted bool) ([]surfacev1.Issue, string) {
	t.Helper()
	host := NewMockHost(t)
	if !options.IncludeConfidential {
		host.EXPECT().IssuesRestricted(ctx, "7").Return(restricted, nil).Once()
	}
	host.EXPECT().MergeRequest(ctx, shop, 42).Return(mr, nil).Once()
	host.EXPECT().Scopes(ctx).Return([]string{gitlab.ScopeAPI}, nil).Once()
	host.EXPECT().User(ctx).Return(panel, nil).Once()
	host.EXPECT().Role(ctx, "7", panel).Return(gitlab.Planner, nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().ClosingIssues(ctx, "7", 42).Return([]gitlab.Issue{
		{Issue: issue("#6")},
		{Issue: issue("#7"), Confidential: true},
		{Issue: issue("acme/ledger#8"), Elsewhere: true},
		{Issue: issue("acme/ledger#9"), Elsewhere: true, Confidential: true},
		{Issue: surfacev1.Issue{Reference: "SHOP-12", Title: "title of SHOP-12"}, External: true},
	}, nil).Once()
	var log strings.Builder
	a := New(host, &log, options)
	_, err := a.Initialize(ctx, asked)
	require.NoError(t, err)
	got, err := a.ReadChange(ctx)
	require.NoError(t, err)
	return got.Issues, log.String()
}

func TestInitialize_DeclaresIssuesOnlyWhereTheTokensUserSeesThemAll(t *testing.T) {
	yes := true
	for role, reads := range map[int]*surfacev1.CapabilitiesReads{0: nil, 10: nil, 15: {Issues: &yes}, 20: {Issues: &yes}, 50: {Issues: &yes}} {
		got, log, err := withRole(t, role, nil)

		require.NoError(t, err)
		assert.Equal(t, surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{
			Reads: reads, Threads: &surfacev1.CapabilitiesThreads{Lines: &yes, Files: &yes}}}, got, role)
		assert.Equal(t, reads == nil, strings.Contains(log, "less than the Planner role"), "a read not offered is never dropped in silence: %d", role)
	}
}

func TestInitialize_ARoleTheTokenMayNotAskForIsAPermissionMissing(t *testing.T) {
	got, log, err := withRole(t, 0, &surfacev1.NotPermitted{Message: "403 insufficient_scope"})

	require.NoError(t, err)
	assert.Nil(t, got.Capabilities.Reads)
	assert.Contains(t, log, "403 insufficient_scope")
}

func TestInitialize_ARoleThatCouldNotBeReadIsAFailureNotAMissingPermission(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "down", Retryable: true}

	_, _, err := withRole(t, 0, down)

	assert.Same(t, down, err)
}

func TestReadChange_LeavesOutWhatSomeReadersMayNotSeeAndCountsIt(t *testing.T) {
	issues, log := reading(t, Options{}, false)

	assert.Equal(t, []surfacev1.Issue{issue("#6"), {Reference: "SHOP-12", Title: "title of SHOP-12"}}, issues)
	assert.Contains(t, log, "left out 2 issue(s) the merge request closes that GitLab marks confidential")
	assert.Contains(t, log, "left out 1 issue(s) the merge request closes in another project")
	assert.Contains(t, log, "1 issue(s) the merge request closes are in an external tracker")
	for _, named := range []string{"#7", "#8", "#9", "ledger", "title of", "body of"} {
		assert.NotContains(t, log, named, "the log counts what was left out and never names it")
	}
}

func TestReadChange_TakesInWhatSomeReadersMayNotSeeOnlyWhenTheOperatorSaysSo(t *testing.T) {
	issues, log := reading(t, Options{IncludeConfidential: true}, true)

	assert.Equal(t, []surfacev1.Issue{issue("#6"), issue("#7"), issue("acme/ledger#8"), issue("acme/ledger#9"), {Reference: "SHOP-12", Title: "title of SHOP-12"}}, issues)
	assert.NotContains(t, log, "left out")
	assert.NotContains(t, log, "title of")
}

func TestReadChange_LeavesOutIssuesThatReadersOfTheMergeRequestMayNotSee(t *testing.T) {
	issues, log := reading(t, Options{}, true)

	assert.Equal(t, []surfacev1.Issue{{Reference: "SHOP-12", Title: "title of SHOP-12"}}, issues)
	assert.Contains(t, log, "left out 1 issue(s) the merge request closes, because not everyone")
	assert.NotContains(t, log, "#6")
}

func TestReadChange_IssuesThatCouldNotBeReadAreAFailedReadNeverNone(t *testing.T) {
	host := NewMockHost(t)
	host.EXPECT().MergeRequest(ctx, shop, 42).Return(mr, nil).Once()
	host.EXPECT().Scopes(ctx).Return([]string{gitlab.ScopeAPI}, nil).Once()
	host.EXPECT().User(ctx).Return(panel, nil).Once()
	host.EXPECT().Role(ctx, "7", panel).Return(gitlab.Planner, nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().ClosingIssues(ctx, "7", 42).Return(nil, &surfacev1.NotThisAdapters{Message: "404"}).Once()
	a := New(host, &strings.Builder{}, Options{})
	_, err := a.Initialize(ctx, asked)
	require.NoError(t, err)

	_, err = a.ReadChange(ctx)

	assert.Equal(t, &surfacev1.CouldNotRead{Message: "404"}, err)
}
