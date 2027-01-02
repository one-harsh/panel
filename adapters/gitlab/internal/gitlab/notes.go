package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A thread, or a comment nobody has replied to, as its first note began it.
type Discussion struct {
	ID   string
	Note int64
	Body string
	// What the first note's author replied, oldest first.
	Replies []string
	// What anyone else replied, oldest first.
	Answers  []Answer
	Resolved bool
	// Empty when GitLab resolved the thread itself, or names nobody.
	ResolvedBy Account
	// Whether someone other than its author last edited Body.
	Edited bool
}

type Answer struct {
	ID   string
	By   Account
	Body string
}

type note struct {
	ID         int64     `json:"id"`
	Body       string    `json:"body"`
	Author     Account   `json:"author"`
	CreatedAt  time.Time `json:"created_at"`
	System     bool      `json:"system"`
	Resolved   bool      `json:"resolved"`
	ResolvedBy Account   `json:"resolved_by"`
	ResolvedAt time.Time `json:"resolved_at"`
	Internal   *bool     `json:"internal"`
	Position   *position `json:"position"`
}

// An account, as GraphQL names it.
type graphID struct {
	ID string `json:"id"`
}

type discussion struct {
	ID    string `json:"id"`
	Notes []note `json:"notes"`
}

// https://docs.gitlab.com/api/discussions/#list-all-merge-request-discussion-items
func (c *Client) discussions(ctx context.Context, project string, iid int) ([]discussion, error) {
	return list[discussion](ctx, c, mergeRequestOf(project, iid)+"/discussions")
}

// The discussions the author began on the merge request, without the notes GitLab
// adds in their name.
func (c *Client) DiscussionsBy(ctx context.Context, project string, iid int, author int64) ([]Discussion, error) {
	listed, err := c.discussions(ctx, project, iid)
	if err != nil {
		return nil, err
	}
	var own []Discussion
	for _, each := range listed {
		if len(each.Notes) == 0 || each.Notes[0].Author.ID != author || each.Notes[0].System {
			continue
		}
		first := each.Notes[0]
		began := Discussion{ID: each.ID, Note: first.ID, Body: first.Body, Resolved: first.Resolved}
		if first.Resolved && !resolvedByPush(first, each.Notes[1:]) {
			began.ResolvedBy = first.ResolvedBy
		}
		for _, reply := range each.Notes[1:] {
			switch {
			case reply.System:
			case reply.Author.ID == author:
				began.Replies = append(began.Replies, reply.Body)
			default:
				began.Answers = append(began.Answers, Answer{ID: strconv.FormatInt(reply.ID, 10), By: reply.Author, Body: reply.Body})
			}
		}
		own = append(own, began)
	}
	if len(own) == 0 {
		return nil, nil
	}
	edited, err := c.editedByOthers(ctx, project, iid)
	if err != nil {
		return nil, err
	}
	for i := range own {
		var listed bool
		if own[i].Edited, listed = edited[own[i].Note]; !listed {
			return nil, &surfacev1.CouldNotRead{Message: fmt.Sprintf("GitLab does not say who edited comment %d", own[i].Note), Retryable: true}
		}
	}
	return own, nil
}

const editors = `query($project: ID!, $iid: String!, $after: String) { projects(ids: [$project]) { nodes { mergeRequest(iid: $iid) { ` +
	`notes(filter: ONLY_COMMENTS, first: 100, after: $after) { nodes { id author { id } lastEditedBy { id } } pageInfo { hasNextPage endCursor } } } } } }`

// Every comment on the merge request, and whether someone other than its author
// may have edited it. Only GraphQL says who edited one.
// https://docs.gitlab.com/api/graphql/reference/objects/#note
func (c *Client) editedByOthers(ctx context.Context, project string, iid int) (map[int64]bool, error) {
	edited := map[int64]bool{}
	var after *string
	for range transport.MaxPages {
		var got struct {
			Projects struct {
				Nodes []struct {
					MergeRequest *struct {
						Notes struct {
							Nodes []struct {
								ID     string   `json:"id"`
								Author *graphID `json:"author"`
								Editor *graphID `json:"lastEditedBy"`
							} `json:"nodes"`
							PageInfo struct {
								HasNextPage bool   `json:"hasNextPage"`
								EndCursor   string `json:"endCursor"`
							} `json:"pageInfo"`
						} `json:"notes"`
					} `json:"mergeRequest"`
				} `json:"nodes"`
			} `json:"projects"`
		}
		err := c.query(ctx, editors, map[string]any{"project": "gid://gitlab/Project/" + project, "iid": strconv.Itoa(iid), "after": after}, &got)
		if err != nil {
			return nil, err
		}
		if len(got.Projects.Nodes) == 0 || got.Projects.Nodes[0].MergeRequest == nil {
			return nil, &surfacev1.CouldNotRead{Message: "GitLab does not say who edited the merge request's comments"}
		}
		listed := got.Projects.Nodes[0].MergeRequest.Notes
		for _, each := range listed.Nodes {
			// Named by kind too, as gid://gitlab/DiffNote/301.
			id, err := strconv.ParseInt(path.Base(each.ID), 10, 64)
			if err != nil {
				return nil, &surfacev1.CouldNotRead{Message: fmt.Sprintf("GitLab names a comment %q", transport.Bounded(each.ID))}
			}
			edited[id] = each.Author == nil || each.Editor != nil && *each.Editor != *each.Author
		}
		if !listed.PageInfo.HasNextPage {
			return edited, nil
		}
		after = &listed.PageInfo.EndCursor
	}
	return nil, &surfacev1.CouldNotRead{Message: fmt.Sprintf("GitLab lists more than %d pages of comments", transport.MaxPages)}
}

// A project can have GitLab resolve a thread when a push changes its lines.
// GitLab then names whoever pushed as the one who resolved it. The only sign is a
// note GitLab adds to the thread right after, in the same name. It also adds one
// when a person resolves a thread by opening an issue, "created #7 to continue
// this discussion".
// https://docs.gitlab.com/user/project/merge_requests/#automatically-resolve-threads-when-they-become-outdated
func resolvedByPush(first note, later []note) bool {
	return slices.ContainsFunc(later, func(each note) bool {
		after := each.CreatedAt.Sub(first.ResolvedAt)
		return each.System && each.Author.ID == first.ResolvedBy.ID && after >= 0 && after < time.Minute && !strings.HasPrefix(each.Body, "created ")
	})
}

// GitLab lets a thread's own author resolve it, whatever their role.
// https://docs.gitlab.com/api/discussions/#update-a-merge-request-thread-note
func (c *Client) Resolve(ctx context.Context, project string, iid int, discussion string) error {
	return c.setResolved(ctx, project, iid, discussion, true)
}

func (c *Client) Unresolve(ctx context.Context, project string, iid int, discussion string) error {
	return c.setResolved(ctx, project, iid, discussion, false)
}

func (c *Client) setResolved(ctx context.Context, project string, iid int, discussion string, resolved bool) error {
	path := mergeRequestOf(project, iid) + "/discussions/" + url.PathEscape(discussion)
	return c.write(ctx, http.MethodPut, path, map[string]bool{"resolved": resolved}, nil)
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

// https://docs.gitlab.com/api/discussions/#add-note-to-an-existing-merge-request-thread
func (c *Client) Reply(ctx context.Context, project string, iid int, discussion, body string) error {
	path := mergeRequestOf(project, iid) + "/discussions/" + url.PathEscape(discussion) + "/notes"
	return c.write(ctx, http.MethodPost, path, map[string]string{"body": body}, nil)
}

// https://docs.gitlab.com/api/notes/#update-a-merge-request-note
func (c *Client) EditComment(ctx context.Context, project string, iid int, note int64, body string) error {
	return c.write(ctx, http.MethodPut, fmt.Sprintf("%s/notes/%d", mergeRequestOf(project, iid), note), map[string]string{"body": body}, nil)
}

// What the user's comment says, if nobody else has edited it. Only GraphQL
// tells who edited a comment last. For a deleted account it names GitLab's
// ghost user. It names nobody for a comment never edited, and may do so where
// the token cannot read users, so the author has to be named too.
// https://docs.gitlab.com/api/graphql/reference/objects/#note
func (c *Client) UneditedByOthers(ctx context.Context, note, user int64) (body string, unedited bool, err error) {
	var got struct {
		Note *struct {
			Body   string   `json:"body"`
			Author *graphID `json:"author"`
			Editor *graphID `json:"lastEditedBy"`
		} `json:"note"`
	}
	err = c.query(ctx, `query($id: NoteID!) { note(id: $id) { body author { id } lastEditedBy { id } } }`,
		map[string]any{"id": fmt.Sprintf("gid://gitlab/Note/%d", note)}, &got)
	if err != nil || got.Note == nil {
		return "", false, err
	}
	own := graphID{ID: fmt.Sprintf("gid://gitlab/User/%d", user)}
	if got.Note.Author == nil || *got.Note.Author != own || got.Note.Editor != nil && *got.Note.Editor != own {
		return "", false, nil
	}
	return got.Note.Body, true, nil
}

// https://docs.gitlab.com/api/graphql/
func (c *Client) query(ctx context.Context, query string, variables map[string]any, into any) error {
	var answer struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	target := c.api.JoinPath("..", "graphql")
	if err := c.sendJSON(ctx, http.MethodPost, target, map[string]any{"query": query, "variables": variables}, &answer); err != nil {
		return err
	}
	// GraphQL reports most failures with a status of 200.
	if len(answer.Errors) > 0 {
		return &surfacev1.CouldNotRead{Message: fmt.Sprintf("POST %s: %s", target.Path, transport.Bounded(answer.Errors[0].Message))}
	}
	if err := json.Unmarshal(answer.Data, into); err != nil {
		return &surfacev1.CouldNotRead{Message: fmt.Sprintf("POST %s: GitLab's answer could not be read: %v", target.Path, err)}
	}
	return nil
}

func mergeRequestOf(project string, iid int) string {
	return fmt.Sprintf("/projects/%s/merge_requests/%d", url.PathEscape(project), iid)
}
