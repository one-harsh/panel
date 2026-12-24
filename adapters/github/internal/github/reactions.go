package github

import (
	"context"
	"fmt"
	"net/http"
)

// GitHub answers alike when Panel has already reacted.
// https://docs.github.com/en/rest/reactions/reactions#create-reaction-for-an-issue-comment
func (c *Client) AcknowledgeInvocation(ctx context.Context, comment int64) error {
	return c.call(ctx, http.MethodPost, fmt.Sprintf("%s/issues/comments/%d/reactions", c.repository(), comment), []byte(`{"content":"eyes"}`), nil)
}
