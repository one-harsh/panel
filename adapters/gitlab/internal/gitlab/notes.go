package gitlab

import (
	"context"
	"fmt"
	"net/url"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// The text of every comment the author has made on the merge request.
// https://docs.gitlab.com/api/notes/#list-all-merge-request-notes
func (c *Client) CommentsBy(ctx context.Context, project string, iid int, author int64) ([]string, error) {
	type note struct {
		Body   string `json:"body"`
		Author struct {
			ID int64 `json:"id"`
		} `json:"author"`
	}
	notes, err := list[note](ctx, c, notesOf(project, iid)+"?activity_filter=only_comments")
	if err != nil {
		return nil, err
	}
	var bodies []string
	for _, note := range notes {
		if note.Author.ID == author {
			bodies = append(bodies, note.Body)
		}
	}
	return bodies, nil
}

// https://docs.gitlab.com/api/notes/#create-a-merge-request-note
func (c *Client) Comment(ctx context.Context, project string, iid int, body string) error {
	var made struct {
		ID int64 `json:"id"`
	}
	path := notesOf(project, iid)
	if err := c.post(ctx, path, map[string]string{"body": body}, &made); err != nil {
		return err
	}
	// GitLab also answers with success when it ran a comment as commands and
	// posted nothing.
	if made.ID == 0 {
		return &surfacev1.CouldNotPublish{Message: fmt.Sprintf("POST %s: GitLab named no comment it made", path)}
	}
	return nil
}

func notesOf(project string, iid int) string {
	return fmt.Sprintf("/projects/%s/merge_requests/%d/notes", url.PathEscape(project), iid)
}
