package gitlab

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const closes = projects + "7/merge_requests/42/closes_issues"

func TestRole_IsTheTokensUsersOnTheProjectAndNoneWhereNoMember(t *testing.T) {
	for want, answer := range map[int]responder{
		20: replying(200, `{"id":900,"username":"panel","access_level":20}`, nil),
		0:  replying(404, `{"message":"404 Not found"}`, nil),
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(asking(instance + "/api/v4/user")).RunAndReturn(replying(200, `{"id":900,"username":"panel"}`, nil)).Once()
		rt.EXPECT().RoundTrip(asking(projects + "7/members/all/900")).RunAndReturn(answer).Once()

		role, err := client.Role(context.Background(), "7")

		require.NoError(t, err)
		assert.Equal(t, want, role)
	}
}

func TestRole_OneThatCouldNotBeReadIsNeverNone(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(instance + "/api/v4/user")).RunAndReturn(replying(403, `{"error":"insufficient_scope"}`, nil)).Once()
	_, err := client.Role(context.Background(), "7")
	var refused *surfacev1.NotPermitted
	assert.ErrorAs(t, err, &refused)

	client, rt = reaching(t)
	rt.EXPECT().RoundTrip(asking(instance + "/api/v4/user")).RunAndReturn(replying(200, `{"id":900}`, nil)).Once()
	rt.EXPECT().RoundTrip(asking(projects + "7/members/all/900")).RunAndReturn(replying(502, ``, nil)).Once()
	_, err = client.Role(context.Background(), "7")
	assert.True(t, surfacev1.Retryable(err))
}

func TestIssuesRestricted_OnlyWhereMoreReadTheMergeRequestsThanTheIssues(t *testing.T) {
	for given, want := range map[string]bool{
		`{"visibility":"public","issues_access_level":"enabled","merge_requests_access_level":"enabled"}`:   false,
		`{"visibility":"public","issues_access_level":"private","merge_requests_access_level":"enabled"}`:   true,
		`{"visibility":"internal","issues_access_level":"private","merge_requests_access_level":"enabled"}`: true,
		`{"visibility":"public","issues_access_level":"private","merge_requests_access_level":"private"}`:   false,
		`{"visibility":"private","issues_access_level":"private","merge_requests_access_level":"enabled"}`:  false,
		`{"visibility":"public"}`: true,
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(asking(projects + "7")).RunAndReturn(replying(200, given, nil)).Once()

		restricted, err := client.IssuesRestricted(context.Background(), "7")

		require.NoError(t, err)
		assert.Equal(t, want, restricted, given)
	}
}

func TestClosingIssues_AreEveryPagesEachAsGitLabNamesIt(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(closes + "?per_page=100")).RunAndReturn(replying(200, `[
		{"id":76,"iid":6,"project_id":7,"title":"Amounts drift","description":"By a cent.","confidential":false,"web_url":"`+instance+`/acme/tools/shop/-/issues/6"},
		{"id":77,"iid":7,"project_id":7,"title":"No text","description":null,"confidential":true}
	]`, http.Header{"Link": {`<` + closes + `?page=2&per_page=100>; rel="next"`}})).Once()
	rt.EXPECT().RoundTrip(asking(closes + "?page=2&per_page=100")).RunAndReturn(replying(200, `[
		{"id":80,"iid":8,"project_id":12,"title":"Ledger","description":"Off.","confidential":false,"web_url":"`+instance+`/acme/ledger/-/work_items/8"},
		{"id":"SHOP-12","title":"External Issue SHOP-12"}
	]`, nil)).Once()

	issues, err := client.ClosingIssues(context.Background(), "7", 42)

	require.NoError(t, err)
	assert.Equal(t, []Issue{
		{Issue: surfacev1.Issue{Reference: "#6", Title: "Amounts drift", Body: "By a cent."}},
		{Issue: surfacev1.Issue{Reference: "#7", Title: "No text"}, Confidential: true},
		{Issue: surfacev1.Issue{Reference: "acme/ledger#8", Title: "Ledger", Body: "Off."}, Elsewhere: true},
		{Issue: surfacev1.Issue{Reference: "SHOP-12", Title: "External Issue SHOP-12"}, External: true},
	}, issues)
}

func TestClosingIssues_WhatGitLabDoesNotSayOfAnIssueCountsAgainstIt(t *testing.T) {
	for given, want := range map[string]struct{ confidential, elsewhere bool }{
		`{"iid":6,"project_id":7}`:                      {confidential: true},
		`{"iid":6,"project_id":7,"confidential":null}`:  {confidential: true},
		`{"iid":6,"confidential":false}`:                {elsewhere: true},
		`{"project_id":7,"title":"Neither"}`:            {confidential: true},
		`{"iid":6,"project_id":7,"confidential":false}`: {},
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(asking(closes + "?per_page=100")).RunAndReturn(replying(200, `[`+given+`]`, nil)).Once()

		issues, err := client.ClosingIssues(context.Background(), "7", 42)

		require.NoError(t, err)
		require.Len(t, issues, 1)
		assert.Equal(t, want.confidential, issues[0].Confidential, given)
		assert.Equal(t, want.elsewhere, issues[0].Elsewhere, given)
		assert.False(t, issues[0].External, "only what carries nothing of GitLab's own is an external tracker's: %s", given)
	}
}

func TestClosingIssues_AnotherProjectIsNamedAsOnAnInstanceUnderAPath(t *testing.T) {
	rt := NewMockRoundTripper(t)
	client, err := New(rt, io.Discard, Options{BaseURL: instance + "/git", Token: token})
	require.NoError(t, err)
	rt.EXPECT().RoundTrip(asking(instance + "/git/api/v4/projects/7/merge_requests/42/closes_issues?per_page=100")).
		RunAndReturn(replying(200, `[{"iid":8,"project_id":12,"confidential":false,"web_url":"`+instance+`/git/acme/ledger/-/issues/8"}]`, nil)).Once()

	issues, err := client.ClosingIssues(context.Background(), "7", 42)

	require.NoError(t, err)
	assert.Equal(t, "acme/ledger#8", issues[0].Reference)
}

func TestClosingIssues_APageThatFailsIsAFailedReadNeverAShorterList(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(closes + "?per_page=100")).
		RunAndReturn(replying(200, `[{"iid":6,"project_id":7,"confidential":false}]`, http.Header{"Link": {`<` + closes + `?page=2>; rel="next"`}})).Once()
	rt.EXPECT().RoundTrip(asking(closes + "?page=2")).RunAndReturn(replying(500, ``, nil)).Once()

	issues, err := client.ClosingIssues(context.Background(), "7", 42)

	assert.True(t, surfacev1.Retryable(err))
	assert.Nil(t, issues)
}
