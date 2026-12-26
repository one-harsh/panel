package gitlab

import (
	"context"
	"fmt"
	"net/http"
)

// A comment that only its author sees until it is published.
type Draft struct {
	ID   int64  `json:"id"`
	Body string `json:"note"`
}

// Only the drafts of the token's user, the one user GitLab shows them to.
// https://docs.gitlab.com/api/draft_notes/#list-all-merge-request-draft-notes
func (c *Client) Drafts(ctx context.Context, project string, iid int) ([]Draft, error) {
	return list[Draft](ctx, c, draftsOf(project, iid))
}

func (c *Client) DeleteDraft(ctx context.Context, project string, iid int, id int64) error {
	return c.write(ctx, http.MethodDelete, fmt.Sprintf("%s/%d", draftsOf(project, iid), id), nil, nil)
}

// https://docs.gitlab.com/api/draft_notes/#create-a-draft-note
func (c *Client) AddDraft(ctx context.Context, project string, iid int, body string, on File) error {
	sent := struct {
		Note     string   `json:"note"`
		Position position `json:"position"`
	}{body, on.on}
	return c.write(ctx, http.MethodPost, draftsOf(project, iid), sent, nil)
}

// Publishes every draft of the token's user, then the summary.
// https://docs.gitlab.com/api/draft_notes/#publish-all-pending-draft-notes
func (c *Client) PublishDrafts(ctx context.Context, project string, iid int, summary string) error {
	return c.write(ctx, http.MethodPost, draftsOf(project, iid)+"/bulk_publish", map[string]string{"note": summary}, nil)
}

func draftsOf(project string, iid int) string { return mergeRequestOf(project, iid) + "/draft_notes" }
