package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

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
}

type Answer struct {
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

type discussion struct {
	ID    string `json:"id"`
	Notes []note `json:"notes"`
}

// https://docs.gitlab.com/api/discussions/#list-all-merge-request-discussion-items
func (c *Client) discussions(ctx context.Context, project string, iid int) ([]discussion, error) {
	return list[discussion](ctx, c, mergeRequestOf(project, iid)+"/discussions")
}

// The discussions the author began on the merge request.
func (c *Client) DiscussionsBy(ctx context.Context, project string, iid int, author int64) ([]Discussion, error) {
	listed, err := c.discussions(ctx, project, iid)
	if err != nil {
		return nil, err
	}
	var own []Discussion
	for _, each := range listed {
		if len(each.Notes) == 0 || each.Notes[0].Author.ID != author {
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
				began.Answers = append(began.Answers, Answer{By: reply.Author, Body: reply.Body})
			}
		}
		own = append(own, began)
	}
	return own, nil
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
	path := mergeRequestOf(project, iid) + "/discussions/" + url.PathEscape(discussion)
	return c.write(ctx, http.MethodPut, path, map[string]bool{"resolved": true}, nil)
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
