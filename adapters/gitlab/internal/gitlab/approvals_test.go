package gitlab

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	mergeRequest42 = projects + "7/merge_requests/42"
	graphql        = instance + "/api/graphql"
	variables      = `,"variables":{"iid":"42","path":"acme/shop"}}`
)

func TestApprovals_ReadsWhatIsRequiredAndWhetherTheUserMayGiveIt(t *testing.T) {
	for answer, want := range map[string]Approvals{
		`{"approvals_required":2,"user_has_approved":false,"user_can_approve":true,"require_password_to_approve":true}`: {Required: 2, MayGive: true, NeedsPassword: true},
		`{"approved":true,"user_has_approved":true,"user_can_approve":false}`:                                           {Given: true},
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(asking(mergeRequest42 + "/approvals")).RunAndReturn(replying(200, answer, nil)).Once()

		got, err := client.Approvals(context.Background(), "7", 42)

		require.NoError(t, err, answer)
		assert.Equal(t, want, got, answer)
	}
}

func TestApprove_NamesTheCommitThatWasReviewed(t *testing.T) {
	client, rt := reaching(t)
	rt.EXPECT().RoundTrip(sending(t, http.MethodPost, mergeRequest42+"/approve", `{"sha":"`+string(head)+`"}`)).RunAndReturn(replying(201, `{}`, nil)).Once()

	require.NoError(t, client.Approve(context.Background(), "7", 42, head))
}

func TestChangeRequestsBlock_IsWhatGitLabChecksBeforeMerging(t *testing.T) {
	const query = `{"query":"query($path: ID!, $iid: String!) { project(fullPath: $path) { mergeRequest(iid: $iid) { mergeabilityChecks { identifier status } } } }"` + variables
	checks := func(some string) string {
		return `{"data":{"project":{"mergeRequest":{"mergeabilityChecks":[{"identifier":"CONFLICT","status":"SUCCESS"}` + some + `]}}}}`
	}
	for answer, want := range map[string]bool{
		checks(`,{"identifier":"REQUESTED_CHANGES","status":"SUCCESS"}`):  true,
		checks(`,{"identifier":"REQUESTED_CHANGES","status":"FAILED"}`):   true,
		checks(`,{"identifier":"REQUESTED_CHANGES","status":"INACTIVE"}`): false,
		checks(``):                  false,
		`{"data":{"project":null}}`: false,
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(sending(t, http.MethodPost, graphql, query)).RunAndReturn(replying(200, answer, nil)).Once()

		got, err := client.ChangeRequestsBlock(context.Background(), "acme/shop", 42)

		require.NoError(t, err, answer)
		assert.Equal(t, want, got, answer)
	}
}

func TestHasRequestedChanges_CountsOnlyTheUsersOwn(t *testing.T) {
	const query = `{"query":"query($path: ID!, $iid: String!) { project(fullPath: $path) { mergeRequest(iid: $iid) { changeRequesters { nodes { id } } } } }"` + variables
	for nodes, want := range map[string]bool{
		`{"id":"gid://gitlab/User/6"},{"id":"gid://gitlab/User/900"}`: true,
		`{"id":"gid://gitlab/User/6"}`:                                false,
		``:                                                            false,
	} {
		client, rt := reaching(t)
		rt.EXPECT().RoundTrip(sending(t, http.MethodPost, graphql, query)).
			RunAndReturn(replying(200, `{"data":{"project":{"mergeRequest":{"changeRequesters":{"nodes":[`+nodes+`]}}}}}`, nil)).Once()

		got, err := client.HasRequestedChanges(context.Background(), "acme/shop", 42, 900)

		require.NoError(t, err, nodes)
		assert.Equal(t, want, got, nodes)
	}
}

func TestRequestChanges_AReasonGitLabGivesIsAFailure(t *testing.T) {
	for name, send := range map[string]func(*Client) error{
		"mergeRequestRequestChanges":          func(c *Client) error { return c.RequestChanges(context.Background(), "acme/shop", 42) },
		"mergeRequestDestroyRequestedChanges": func(c *Client) error { return c.WithdrawChangeRequest(context.Background(), "acme/shop", 42) },
	} {
		mutation := `{"query":"mutation($path: ID!, $iid: String!) { result: ` + name + `(input: {projectPath: $path, iid: $iid}) { errors } }"` + variables
		for errors, fails := range map[string]bool{`[]`: false, `["Invalid permissions"]`: true} {
			client, rt := reaching(t)
			rt.EXPECT().RoundTrip(sending(t, http.MethodPost, graphql, mutation)).
				RunAndReturn(replying(200, `{"data":{"result":{"errors":`+errors+`}}}`, nil)).Once()

			err := send(client)

			if !fails {
				require.NoError(t, err, name)
				continue
			}
			var said *surfacev1.CouldNotRead
			require.ErrorAs(t, err, &said, name)
			assert.Contains(t, said.Message, "Invalid permissions", name)
		}
	}
}
