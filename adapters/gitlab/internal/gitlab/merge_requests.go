package gitlab

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type MergeRequest struct {
	Open        bool
	Head        surfacev1.Revision
	Target      string
	Description string
	// The target project's id, which stays the same when it is renamed.
	Project string
	// The target project's page.
	Web       string
	Author    int64
	Reviewers []Account
	FromFork  bool
	Pipeline  Pipeline
}

// project is a path, such as group/subgroup/project, or an id.
// https://docs.gitlab.com/api/merge_requests/#retrieve-a-merge-request
func (c *Client) MergeRequest(ctx context.Context, project string, iid int) (MergeRequest, error) {
	var got struct {
		ProjectID   int64     `json:"project_id"`
		State       string    `json:"state"`
		Title       string    `json:"title"`
		Description string    `json:"description"`
		SHA         string    `json:"sha"`
		Target      string    `json:"target_branch"`
		WebURL      string    `json:"web_url"`
		Author      Account   `json:"author"`
		Reviewers   []Account `json:"reviewers"`
		SourceID    int64     `json:"source_project_id"`
		Source      string    `json:"source_branch"`
		Pipeline    struct {
			ID  int64  `json:"id"`
			SHA string `json:"sha"`
			Ref string `json:"ref"`
		} `json:"head_pipeline"`
	}
	path := fmt.Sprintf("/projects/%s/merge_requests/%d", url.PathEscape(project), iid)
	if err := c.get(ctx, path, nil, &got); err != nil {
		return MergeRequest{}, err
	}
	if got.ProjectID == 0 {
		return MergeRequest{}, &surfacev1.CouldNotRead{Message: fmt.Sprintf("GET %s: GitLab named no project for merge request %d", path, iid)}
	}
	if got.SHA == "" {
		return MergeRequest{}, &surfacev1.CouldNotRead{Retryable: true, Message: fmt.Sprintf(
			"GET %s: GitLab named no head for merge request %d: it has no commits, or was only just created", path, iid)}
	}
	web, _, _ := strings.Cut(got.WebURL, "/-/")
	mr := MergeRequest{
		// The other states are closed, merged, and locked while merging.
		Open:    got.State == "opened",
		Head:    surfacev1.Revision(got.SHA),
		Target:  got.Target,
		Project: strconv.FormatInt(got.ProjectID, 10),
		Web:     web,
		Author:  got.Author.ID,
		// The title is part of what the author claims, and may be all there is.
		Description: got.Title,
		Reviewers:   got.Reviewers,
		FromFork:    got.SourceID != got.ProjectID,
		Pipeline:    Pipeline{Commit: surfacev1.Revision(got.SHA), Branch: got.Source},
	}
	// GitLab can still name an earlier head's pipeline. One that tests the merged
	// result runs on a commit GitLab made for it, not on the head.
	// https://docs.gitlab.com/ci/pipelines/merged_results_pipelines/
	merged := fmt.Sprintf("refs/merge-requests/%d/merge", iid)
	if got.Pipeline.ID != 0 && (got.Pipeline.SHA == got.SHA || got.Pipeline.Ref == merged) {
		mr.Pipeline = Pipeline{ID: got.Pipeline.ID, Commit: surfacev1.Revision(got.Pipeline.SHA)}
	}
	if got.Description != "" {
		mr.Description += "\n\n" + got.Description
	}
	return mr, nil
}

// The merge base is worked out from the target's current tip. The one GitLab
// records with the merge request's diff is filled in later, so it can be out of
// date. GitLab also keeps a fork's head in the target project, so nothing is
// read from the fork.
// https://docs.gitlab.com/api/merge_requests/#empty-api-fields-for-new-merge-requests
// https://docs.gitlab.com/user/project/merge_requests/merge_request_troubleshooting/#check-out-merge-requests-locally-through-the-head-ref
func (c *Client) MergeBase(ctx context.Context, project, target string, head surfacev1.Revision) (surfacev1.Revision, error) {
	repository := "/projects/" + url.PathEscape(project) + "/repository"
	// merge_base also accepts tags, so a tag with the target's name could hide
	// part of the change. Reading the target as a branch first avoids that.
	// https://docs.gitlab.com/api/repositories/#get-merge-base
	var branch struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	if err := c.get(ctx, repository+"/branches/"+url.PathEscape(target), nil, &branch); err != nil {
		return "", err
	}
	if branch.Commit.ID == "" {
		return "", &surfacev1.CouldNotRead{Message: fmt.Sprintf("GitLab named no commit for the target %q", target)}
	}
	var base struct {
		ID string `json:"id"`
	}
	if err := c.get(ctx, repository+"/merge_base", url.Values{"refs[]": {branch.Commit.ID, string(head)}}, &base); err != nil {
		return "", err
	}
	if base.ID == "" {
		return "", &surfacev1.CouldNotRead{Message: fmt.Sprintf("GitLab named no merge base of %s and the target %q", head, target)}
	}
	return surfacev1.Revision(base.ID), nil
}
