package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (c *Client) Reply(ctx context.Context, number int, thread Thread, body string) error {
	sent, err := json.Marshal(map[string]string{"body": body})
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPost, fmt.Sprintf("%s/pulls/%d/comments/%d/replies", c.repository(), number, thread.Comment), sent, nil)
}

const collapse = `mutation($comment:ID!){minimizeComment(input:{subjectId:$comment,classifier:RESOLVED}){clientMutationId}}`

// Folds the comment under the label "resolved". GitHub still counts its thread
// as unresolved.
func (c *Client) Collapse(ctx context.Context, thread Thread) error {
	return c.query(ctx, collapse, map[string]any{"comment": thread.ID}, &struct{}{})
}

const (
	reviewThreads = `query($owner:String!,$name:String!,$number:Int!,$after:String){repository(owner:$owner,name:$name){pullRequest(number:$number){` +
		`reviewThreads(first:100,after:$after){nodes{id isResolved resolvedBy{databaseId login} comments(first:1){nodes{id lastEditedAt}}} pageInfo{hasNextPage endCursor}}}}}`
	resolve   = `mutation($thread:ID!){resolveReviewThread(input:{threadId:$thread}){clientMutationId}}`
	unresolve = `mutation($thread:ID!){unresolveReviewThread(input:{threadId:$thread}){clientMutationId}}`
)

type reviewThread struct {
	ID         string `json:"id"`
	Resolved   bool   `json:"isResolved"`
	ResolvedBy *struct {
		ID    int64  `json:"databaseId"`
		Login string `json:"login"`
	} `json:"resolvedBy"`
	Comments struct {
		Nodes []struct {
			ID string `json:"id"`
			// Null when it was never edited.
			Edited *time.Time `json:"lastEditedAt"`
		} `json:"nodes"`
	} `json:"comments"`
}

// Stops at the first thread for which visit returns false.
func (c *Client) reviewThreads(ctx context.Context, number int, visit func(reviewThread) bool) error {
	var after *string
	for range transport.MaxPages {
		var data struct {
			Repository struct {
				PullRequest struct {
					Threads struct {
						Nodes    []reviewThread `json:"nodes"`
						PageInfo struct {
							HasNextPage bool   `json:"hasNextPage"`
							EndCursor   string `json:"endCursor"`
						} `json:"pageInfo"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		if err := c.query(ctx, reviewThreads, map[string]any{"owner": c.owner, "name": c.name, "number": number, "after": after}, &data); err != nil {
			return err
		}
		listed := data.Repository.PullRequest.Threads
		for _, each := range listed.Nodes {
			if !visit(each) {
				return nil
			}
		}
		if !listed.PageInfo.HasNextPage {
			return nil
		}
		after = &listed.PageInfo.EndCursor
	}
	return &surfacev1.CouldNotRead{Message: fmt.Sprintf("GitHub lists more than %d pages of threads", transport.MaxPages)}
}

func (c *Client) Resolve(ctx context.Context, number int, thread Thread) error {
	found, err := c.reviewThread(ctx, number, thread)
	if err != nil || found.Resolved {
		return err
	}
	return c.query(ctx, resolve, map[string]any{"thread": found.ID}, &struct{}{})
}

// Only the change's author's resolution is undone: one by another person or a
// program stands. Says whether the thread is open now.
func (c *Client) Unresolve(ctx context.Context, pr PullRequest, thread Thread) (bool, error) {
	found, err := c.reviewThread(ctx, pr.number, thread)
	switch {
	case err != nil:
		return false, err
	case !found.Resolved:
		return true, nil
	case c.resolution(found, pr.author).By != surfacev1.ThreadResolvedByAuthor:
		return false, nil
	}
	return true, c.query(ctx, unresolve, map[string]any{"thread": found.ID}, &struct{}{})
}

// GitHub resolves a thread by an id of its own, which only this listing gives.
func (c *Client) reviewThread(ctx context.Context, number int, thread Thread) (reviewThread, error) {
	var found *reviewThread
	err := c.reviewThreads(ctx, number, func(each reviewThread) bool {
		for _, first := range each.Comments.Nodes {
			if first.ID == thread.ID {
				found = &each
			}
		}
		return found == nil
	})
	switch {
	case err != nil:
		return reviewThread{}, err
	case found == nil:
		return reviewThread{}, &surfacev1.CouldNotRead{Message: fmt.Sprintf("GitHub lists no thread for comment %s", thread.URL)}
	}
	return *found, nil
}

// The threads whose first comment was edited, by that comment's id. Panel edits
// none of its own, so another person or program did.
func (c *Client) editedThreads(ctx context.Context, number int) (map[string]bool, error) {
	edited := map[string]bool{}
	err := c.reviewThreads(ctx, number, func(each reviewThread) bool {
		for _, first := range each.Comments.Nodes {
			if first.Edited != nil {
				edited[first.ID] = true
			}
		}
		return true
	})
	return edited, err
}

type Resolution struct {
	By surfacev1.ThreadResolvedBy
	// Empty when GitHub names nobody.
	Login string
}

// The resolved threads, by their first comment's id.
func (c *Client) Resolutions(ctx context.Context, pr PullRequest) (map[string]Resolution, error) {
	resolved := map[string]Resolution{}
	err := c.reviewThreads(ctx, pr.number, func(each reviewThread) bool {
		if each.Resolved {
			for _, first := range each.Comments.Nodes {
				resolved[first.ID] = c.resolution(each, pr.author)
			}
		}
		return true
	})
	return resolved, err
}

func (c *Client) Role(ctx context.Context, pr PullRequest, by Account) (surfacev1.Role, error) {
	switch by.ID {
	// First: a pull request whose author's account is gone names nobody either.
	case 0:
		return surfacev1.RoleOther, nil
	case pr.author:
		return surfacev1.RoleAuthor, nil
	}
	writes, err := c.MayWrite(ctx, by)
	switch {
	case err != nil:
		return "", err
	case writes:
		return surfacev1.RoleWriter, nil
	}
	return surfacev1.RoleOther, nil
}

// GitHub says whether an account is a member or a collaborator beside each
// comment, but either may be able only to read, so it is asked for each.
func (c *Client) MayWrite(ctx context.Context, by Account) (bool, error) {
	if by.ID == 0 || isBot(by.Login) {
		return false, nil
	}
	var granted struct {
		// GitHub gives maintain as write, and triage as read.
		Permission string `json:"permission"`
	}
	err := c.call(ctx, http.MethodGet, c.repository()+"/collaborators/"+url.PathEscape(by.Login)+"/permission", nil, &granted)
	var unknown *surfacev1.NotThisAdapters
	switch {
	case errors.As(err, &unknown):
		return false, nil
	case err != nil:
		return false, err
	}
	return granted.Permission == "admin" || granted.Permission == "write", nil
}

// Only a bot's login can hold brackets.
func isBot(login string) bool { return strings.HasSuffix(login, "[bot]") }

func (c *Client) resolution(thread reviewThread, author int64) Resolution {
	by := thread.ResolvedBy
	switch {
	case by == nil:
		return Resolution{By: surfacev1.ThreadResolvedByProgram}
	case by.ID == author:
		return Resolution{By: surfacev1.ThreadResolvedByAuthor, Login: by.Login}
	// GitHub returns a bot as a User here.
	case isBot(by.Login):
		return Resolution{By: surfacev1.ThreadResolvedByProgram, Login: by.Login}
	}
	return Resolution{By: surfacev1.ThreadResolvedByPerson, Login: by.Login}
}
