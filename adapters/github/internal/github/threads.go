package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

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
		`reviewThreads(first:100,after:$after){nodes{id isResolved comments(first:1){nodes{id}}} pageInfo{hasNextPage endCursor}}}}}`
	resolve = `mutation($thread:ID!){resolveReviewThread(input:{threadId:$thread}){clientMutationId}}`
)

type node struct {
	ID string `json:"id"`
}

// GitHub resolves a thread by an id of its own, which only this listing gives.
func (c *Client) Resolve(ctx context.Context, number int, thread Thread) error {
	var after *string
	for range transport.MaxPages {
		var data struct {
			Repository struct {
				PullRequest struct {
					Threads struct {
						Nodes []struct {
							node
							Resolved bool `json:"isResolved"`
							Comments struct {
								Nodes []node `json:"nodes"`
							} `json:"comments"`
						} `json:"nodes"`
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
			if !slices.Contains(each.Comments.Nodes, node{thread.ID}) {
				continue
			}
			if each.Resolved {
				return nil
			}
			return c.query(ctx, resolve, map[string]any{"thread": each.ID}, &struct{}{})
		}
		if !listed.PageInfo.HasNextPage {
			break
		}
		after = &listed.PageInfo.EndCursor
	}
	return &surfacev1.CouldNotRead{Message: fmt.Sprintf("GitHub lists no thread for comment %s", thread.URL)}
}
