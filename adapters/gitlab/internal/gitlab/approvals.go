package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Where a merge request's approvals stand for the token's user.
type Approvals struct {
	// Always 0 where the plan has no required approvals.
	Required int
	Given    bool
	// GitLab says no to a user who has already approved.
	MayGive       bool
	NeedsPassword bool
}

// https://docs.gitlab.com/api/merge_request_approvals/#retrieve-approval-state-for-a-merge-request
func (c *Client) Approvals(ctx context.Context, project string, iid int) (Approvals, error) {
	var got struct {
		Required      int  `json:"approvals_required"`
		Given         bool `json:"user_has_approved"`
		MayGive       bool `json:"user_can_approve"`
		NeedsPassword bool `json:"require_password_to_approve"`
	}
	if err := c.get(ctx, mergeRequestOf(project, iid)+"/approvals", nil, &got); err != nil {
		return Approvals{}, err
	}
	return Approvals(got), nil
}

// GitLab refuses if the merge request is no longer at head.
// https://docs.gitlab.com/api/merge_request_approvals/#approve-a-merge-request
func (c *Client) Approve(ctx context.Context, project string, iid int, head surfacev1.Revision) error {
	return c.write(ctx, http.MethodPost, mergeRequestOf(project, iid)+"/approve", map[string]string{"sha": string(head)}, nil)
}

// https://docs.gitlab.com/api/merge_request_approvals/#unapprove-a-merge-request
func (c *Client) WithdrawApproval(ctx context.Context, project string, iid int) error {
	return c.write(ctx, http.MethodPost, mergeRequestOf(project, iid)+"/unapprove", nil, nil)
}

// Whether a request for changes stops this merge request from merging, which
// depends on the plan. The REST API doesn't say.
// https://docs.gitlab.com/api/graphql/reference/#mergerequestmergeabilitycheck
func (c *Client) ChangeRequestsBlock(ctx context.Context, path string, iid int) (bool, error) {
	var got struct {
		Project struct {
			MergeRequest struct {
				Checks []struct {
					Identifier string `json:"identifier"`
					Status     string `json:"status"`
				} `json:"mergeabilityChecks"`
			} `json:"mergeRequest"`
		} `json:"project"`
	}
	err := c.query(ctx, `query($path: ID!, $iid: String!) { project(fullPath: $path) { mergeRequest(iid: $iid) { mergeabilityChecks { identifier status } } } }`,
		map[string]any{"path": path, "iid": strconv.Itoa(iid)}, &got)
	if err != nil {
		return false, err
	}
	for _, check := range got.Project.MergeRequest.Checks {
		if check.Identifier == "REQUESTED_CHANGES" {
			return check.Status != "INACTIVE", nil
		}
	}
	return false, nil
}

// Whether a request for changes by the user still stands.
// https://docs.gitlab.com/api/graphql/reference/#mergerequest
func (c *Client) HasRequestedChanges(ctx context.Context, path string, iid int, user int64) (bool, error) {
	var got struct {
		Project struct {
			MergeRequest struct {
				Requesters struct {
					Nodes []graphID `json:"nodes"`
				} `json:"changeRequesters"`
			} `json:"mergeRequest"`
		} `json:"project"`
	}
	err := c.query(ctx, `query($path: ID!, $iid: String!) { project(fullPath: $path) { mergeRequest(iid: $iid) { changeRequesters { nodes { id } } } } }`,
		map[string]any{"path": path, "iid": strconv.Itoa(iid)}, &got)
	if err != nil {
		return false, err
	}
	return slices.Contains(got.Project.MergeRequest.Requesters.Nodes, graphID{ID: fmt.Sprintf("gid://gitlab/User/%d", user)}), nil
}

// https://docs.gitlab.com/api/graphql/reference/#mutationmergerequestrequestchanges
func (c *Client) RequestChanges(ctx context.Context, path string, iid int) error {
	return c.mutate(ctx, "mergeRequestRequestChanges", path, iid)
}

// https://docs.gitlab.com/api/graphql/reference/#mutationmergerequestdestroyrequestedchanges
func (c *Client) WithdrawChangeRequest(ctx context.Context, path string, iid int) error {
	return c.mutate(ctx, "mergeRequestDestroyRequestedChanges", path, iid)
}

func (c *Client) mutate(ctx context.Context, name, path string, iid int) error {
	var got struct {
		Result struct {
			Errors []string `json:"errors"`
		} `json:"result"`
	}
	err := c.query(ctx, `mutation($path: ID!, $iid: String!) { result: `+name+`(input: {projectPath: $path, iid: $iid}) { errors } }`,
		map[string]any{"path": path, "iid": strconv.Itoa(iid)}, &got)
	if err != nil {
		return err
	}
	if len(got.Result.Errors) > 0 {
		return &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: %s", name, transport.Bounded(got.Result.Errors[0]))}
	}
	return nil
}
