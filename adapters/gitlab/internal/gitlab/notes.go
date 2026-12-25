package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A thread, or a comment nobody has replied to, as its first note began it.
type Discussion struct {
	ID   string
	Note int64
	Body string
}

// The discussions the author began on the merge request.
// https://docs.gitlab.com/api/discussions/#list-all-merge-request-discussion-items
func (c *Client) DiscussionsBy(ctx context.Context, project string, iid int, author int64) ([]Discussion, error) {
	type discussion struct {
		ID    string `json:"id"`
		Notes []struct {
			ID     int64  `json:"id"`
			Body   string `json:"body"`
			Author struct {
				ID int64 `json:"id"`
			} `json:"author"`
		} `json:"notes"`
	}
	listed, err := list[discussion](ctx, c, mergeRequestOf(project, iid)+"/discussions")
	if err != nil {
		return nil, err
	}
	var own []Discussion
	for _, each := range listed {
		if len(each.Notes) > 0 && each.Notes[0].Author.ID == author {
			own = append(own, Discussion{ID: each.ID, Note: each.Notes[0].ID, Body: each.Notes[0].Body})
		}
	}
	return own, nil
}

// https://docs.gitlab.com/api/notes/#create-a-merge-request-note
func (c *Client) Comment(ctx context.Context, project string, iid int, body string) error {
	var made struct {
		ID int64 `json:"id"`
	}
	path := mergeRequestOf(project, iid) + "/notes"
	if err := c.write(ctx, http.MethodPost, path, map[string]string{"body": body}, &made); err != nil {
		return err
	}
	// GitLab also answers with success when it ran a comment as commands and
	// posted nothing.
	if made.ID == 0 {
		return &surfacev1.CouldNotPublish{Message: fmt.Sprintf("POST %s: GitLab named no comment it made", path)}
	}
	return nil
}

// https://docs.gitlab.com/api/notes/#update-a-merge-request-note
func (c *Client) EditComment(ctx context.Context, project string, iid int, note int64, body string) error {
	return c.write(ctx, http.MethodPut, fmt.Sprintf("%s/notes/%d", mergeRequestOf(project, iid), note), map[string]string{"body": body}, nil)
}

func mergeRequestOf(project string, iid int) string {
	return fmt.Sprintf("/projects/%s/merge_requests/%d", url.PathEscape(project), iid)
}
