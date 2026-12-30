package gitlab

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	head      = surfacev1.Revision("9f2c0000000000000000000000000000000000aa")
	tip       = "77de000000000000000000000000000000000000"
	mergeBase = surfacev1.Revision("41ab000000000000000000000000000000000000")

	projects = instance + "/api/v4/projects/"
)

func mergeRequest(t *testing.T, project, body string) (MergeRequest, error) {
	t.Helper()
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(projects + project + "/merge_requests/42")).RunAndReturn(replying(200, body, nil)).Once()
	return client.MergeRequest(context.Background(), "acme/tools/shop", 42)
}

func TestMergeRequest_ReadsTheChangeAndItsDescriptionTitleFirst(t *testing.T) {
	// The merge request is from a fork, so GitLab names two projects. Panel
	// reads the target one.
	mr, err := mergeRequest(t, "acme%2Ftools%2Fshop", `{"id":900,"iid":42,"project_id":7,"target_project_id":7,"source_project_id":12,"state":"opened",
		"title":"Round amounts","description":"Round every amount.","sha":"`+string(head)+`","source_branch":"rounding","target_branch":"release/2.0","author":{"id":6,"username":"kim"},"reviewers":[{"id":900,"username":"panel"}],
		"web_url":"`+instance+`/acme/tools/shop/-/merge_requests/42","diff_refs":{"base_sha":"1162000000000000000000000000000000000000","head_sha":"e82e000000000000000000000000000000000000","start_sha":"1162000000000000000000000000000000000000"}}`)

	require.NoError(t, err)
	assert.Equal(t, MergeRequest{Open: true, Head: head, Target: "release/2.0", Description: "Round amounts\n\nRound every amount.", Project: "7", Web: instance + "/acme/tools/shop", Author: 6, Reviewers: []Account{{ID: 900, Username: "panel"}}, FromFork: true, Pipeline: Pipeline{Commit: head, Branch: "rounding"}}, mr)
}

func TestMergeRequest_WithNoDescriptionIsDescribedByItsTitle(t *testing.T) {
	for _, description := range []string{`null`, `""`} {
		mr, err := mergeRequest(t, "acme%2Ftools%2Fshop", `{"project_id":7,"state":"opened","title":"Round amounts","description":`+description+`,"sha":"`+string(head)+`"}`)

		require.NoError(t, err)
		assert.Equal(t, "Round amounts", mr.Description, description)
	}
}

func TestMergeRequest_OnlyAnOpenedOneIsOpen(t *testing.T) {
	for state, open := range map[string]bool{"opened": true, "closed": false, "merged": false, "locked": false} {
		mr, err := mergeRequest(t, "acme%2Ftools%2Fshop", `{"project_id":7,"state":"`+state+`","sha":"`+string(head)+`"}`)

		require.NoError(t, err)
		assert.Equal(t, open, mr.Open, state)
	}
}

func TestMergeRequest_OneGitLabGivesNoHeadOrProjectIsAFailedRead(t *testing.T) {
	for body, retryable := range map[string]bool{
		`{"project_id":7,"state":"opened","sha":null}`:    true,
		`{"state":"opened","sha":"` + string(head) + `"}`: false,
	} {
		_, err := mergeRequest(t, "acme%2Ftools%2Fshop", body)

		var failed *surfacev1.CouldNotRead
		require.ErrorAs(t, err, &failed, body)
		assert.Equal(t, retryable, failed.Retryable, body)
	}
}

func TestMergeRequest_OneGitLabDoesNotShowIsUnknown(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(projects + "7/merge_requests/42")).RunAndReturn(replying(404, `{"message":"404 Not found"}`, nil)).Once()

	_, err := client.MergeRequest(context.Background(), "7", 42)

	var unknown *surfacev1.NotThisAdapters
	require.ErrorAs(t, err, &unknown)
	assert.Contains(t, unknown.Message, "may not see it", "GitLab does not tell the two apart, so the operator is told both")
}

func TestMergeBase_IsTheHeadsWithTheTargetBranchAsItIsNow(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(projects + "7/repository/branches/release%2F2.0")).RunAndReturn(replying(200, `{"name":"release/2.0","commit":{"id":"`+tip+`"}}`, nil)).Once()
	// Asked by commit, so a tag with the target's name cannot be used.
	rt.EXPECT().RoundTrip(asking(projects + "7/repository/merge_base?refs%5B%5D=" + tip + "&refs%5B%5D=" + string(head))).
		RunAndReturn(replying(200, `{"id":"`+string(mergeBase)+`","short_id":"41ab0000"}`, nil)).Once()

	base, err := client.MergeBase(context.Background(), "7", "release/2.0", head)

	require.NoError(t, err)
	assert.Equal(t, mergeBase, base)
}

func TestMergeBase_ATargetOrABaseGitLabDoesNotNameIsAFailedRead(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(projects + "7/repository/branches/main")).RunAndReturn(replying(200, `{"name":"main"}`, nil)).Once()
	_, err := client.MergeBase(context.Background(), "7", "main", head)
	var failed *surfacev1.CouldNotRead
	assert.ErrorAs(t, err, &failed)

	client, rt = reaching(t)
	rt.EXPECT().RoundTrip(asking(projects + "7/repository/branches/main")).RunAndReturn(replying(200, `{"commit":{"id":"`+tip+`"}}`, nil)).Once()
	rt.EXPECT().RoundTrip(asking(projects + "7/repository/merge_base?refs%5B%5D=" + tip + "&refs%5B%5D=" + string(head))).RunAndReturn(replying(200, `{}`, nil)).Once()
	_, err = client.MergeBase(context.Background(), "7", "main", head)
	failed = nil
	assert.ErrorAs(t, err, &failed)
}

func TestMergeBase_AFailedCallIsPassedOn(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(asking(projects + "7/repository/branches/main")).RunAndReturn(replying(403, `{"message":"403 Forbidden"}`, nil)).Once()
	_, err := client.MergeBase(context.Background(), "7", "main", head)
	var refused *surfacev1.NotPermitted
	assert.ErrorAs(t, err, &refused)

	client, rt = reaching(t)
	rt.EXPECT().RoundTrip(asking(projects + "7/repository/branches/main")).RunAndReturn(replying(200, `{"commit":{"id":"`+tip+`"}}`, nil)).Once()
	rt.EXPECT().RoundTrip(asking(projects + "7/repository/merge_base?refs%5B%5D=" + tip + "&refs%5B%5D=" + string(head))).RunAndReturn(replying(502, ``, nil)).Once()
	_, err = client.MergeBase(context.Background(), "7", "main", head)
	assert.True(t, surfacev1.Retryable(err))
}
