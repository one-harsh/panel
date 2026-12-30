package gitlab

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	StatusFailed  = "failed"
	StatusSuccess = "success"
)

type Status struct {
	State string
	By    int64
}

// The latest status with this name, and an empty one if there is none.
// https://docs.gitlab.com/api/commits/#list-commit-statuses
func (c *Client) Status(ctx context.Context, project, name string, on Pipeline) (Status, error) {
	var statuses []struct {
		ID     int64   `json:"id"`
		State  string  `json:"status"`
		Author Account `json:"author"`
	}
	query := url.Values{"name": {name}, "per_page": {"100"}}
	if on.ID != 0 {
		query.Set("pipeline_id", strconv.FormatInt(on.ID, 10))
	}
	path := "/projects/" + url.PathEscape(project) + "/repository/commits/" + url.PathEscape(string(on.Commit)) + "/statuses"
	if err := c.get(ctx, path, query, &statuses); err != nil {
		return Status{}, err
	}
	var latest int64
	var status Status
	for _, each := range statuses {
		if each.ID > latest {
			latest, status = each.ID, Status{State: each.State, By: each.Author.ID}
		}
	}
	return status, nil
}

// Without a pipeline's id, GitLab adds the status to the branch's newest pipeline
// for the commit, or starts one that holds only the status.
// https://docs.gitlab.com/api/commits/#set-commit-pipeline-status
func (c *Client) SetStatus(ctx context.Context, project, name string, on Pipeline, state, description, link string) error {
	sent := struct {
		State       string `json:"state"`
		Name        string `json:"name"`
		Description string `json:"description"`
		TargetURL   string `json:"target_url"`
		PipelineID  int64  `json:"pipeline_id,omitempty"`
		Ref         string `json:"ref,omitempty"`
	}{state, name, description, link, on.ID, on.Branch}
	return c.write(ctx, http.MethodPost, "/projects/"+url.PathEscape(project)+"/statuses/"+url.PathEscape(string(on.Commit)), sent, nil)
}

// Where a status counts towards merging a merge request.
type Pipeline struct {
	ID int64
	// The merge request's head or, in a pipeline that tests the merged result, the
	// commit GitLab made for it.
	Commit surfacev1.Revision
	// Set only while there is no pipeline.
	Branch string
}
