package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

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
		`reviewThreads(first:100,after:$after){nodes{id isResolved resolvedBy{databaseId login} comments(first:1){nodes{id}}} pageInfo{hasNextPage endCursor}}}}}`
	resolve = `mutation($thread:ID!){resolveReviewThread(input:{threadId:$thread}){clientMutationId}}`
)

type node struct {
	ID string `json:"id"`
}

type reviewThread struct {
	node
	Resolved   bool `json:"isResolved"`
	ResolvedBy *struct {
		ID    int64  `json:"databaseId"`
		Login string `json:"login"`
	} `json:"resolvedBy"`
	Comments struct {
		Nodes []node `json:"nodes"`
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

// GitHub resolves a thread by an id of its own, which only this listing gives.
func (c *Client) Resolve(ctx context.Context, number int, thread Thread) error {
	var found *reviewThread
	err := c.reviewThreads(ctx, number, func(each reviewThread) bool {
		if slices.Contains(each.Comments.Nodes, node{thread.ID}) {
			found = &each
		}
		return found == nil
	})
	switch {
	case err != nil:
		return err
	case found == nil:
		return &surfacev1.CouldNotRead{Message: fmt.Sprintf("GitHub lists no thread for comment %s", thread.URL)}
	case found.Resolved:
		return nil
	}
	return c.query(ctx, resolve, map[string]any{"thread": found.ID}, &struct{}{})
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

func (c *Client) resolution(thread reviewThread, author int64) Resolution {
	by := thread.ResolvedBy
	switch {
	case by == nil:
		return Resolution{By: surfacev1.ThreadResolvedByProgram}
	case by.ID == author:
		return Resolution{By: surfacev1.ThreadResolvedByAuthor, Login: by.Login}
	// GitHub returns a bot as a User here, and only a bot's login can hold
	// brackets.
	case strings.HasSuffix(by.Login, "[bot]"):
		return Resolution{By: surfacev1.ThreadResolvedByProgram, Login: by.Login}
	}
	return Resolution{By: surfacev1.ThreadResolvedByPerson, Login: by.Login}
}
