package gitlab

import (
	"context"
	"fmt"
	"net/http"

	"github.com/one-harsh/panel/adapters/internal/lines"
)

// A comment that only its author sees until it is published.
type Draft struct {
	ID   int64  `json:"id"`
	Body string `json:"note"`
}

// Where a thread goes in the diff. With no lines, it goes on the file.
type Spot struct {
	File  File
	Lines lines.Range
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
func (c *Client) AddDraft(ctx context.Context, project string, iid int, body string, on Spot) error {
	sent := struct {
		Note     string   `json:"note"`
		Position position `json:"position"`
	}{body, on.position()}
	return c.write(ctx, http.MethodPost, draftsOf(project, iid), sent, nil)
}

// A draft that replies on a thread. Once published, it leaves the thread
// resolved or open as asked, and so reopens one that was resolved.
// https://docs.gitlab.com/api/draft_notes/#create-a-draft-note
func (c *Client) AddReply(ctx context.Context, project string, iid int, discussion, body string, resolve bool) error {
	sent := struct {
		Note       string `json:"note"`
		Discussion string `json:"in_reply_to_discussion_id"`
		Resolve    bool   `json:"resolve_discussion"`
	}{body, discussion, resolve}
	return c.write(ctx, http.MethodPost, draftsOf(project, iid), sent, nil)
}

func (s Spot) position() position {
	at := s.File.on
	if s.Lines == (lines.Range{}) {
		return at
	}
	start, end := s.File.shown[s.Lines.Start], s.File.shown[s.Lines.End]
	at.Type, at.OldLine, at.NewLine = "text", end.Old, end.New
	if start != end {
		at.Range = &lineRange{Start: start, End: end}
	}
	return at
}

// Publishes every draft of the token's user, then the summary, if there is one.
// https://docs.gitlab.com/api/draft_notes/#publish-all-pending-draft-notes
func (c *Client) PublishDrafts(ctx context.Context, project string, iid int, summary string) error {
	sent := struct {
		Note string `json:"note,omitempty"`
	}{summary}
	return c.write(ctx, http.MethodPost, draftsOf(project, iid)+"/bulk_publish", sent, nil)
}

func draftsOf(project string, iid int) string { return mergeRequestOf(project, iid) + "/draft_notes" }
