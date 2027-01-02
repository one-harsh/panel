package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// GitHub answers alike when Panel has already reacted.
// https://docs.github.com/en/rest/reactions/reactions#create-reaction-for-an-issue-comment
func (c *Client) AcknowledgeInvocation(ctx context.Context, comment int64) error {
	react := func(kind string) error {
		return c.call(ctx, http.MethodPost, fmt.Sprintf("%s/%s/comments/%d/reactions", c.repository(), kind, comment), []byte(`{"content":"eyes"}`), nil)
	}
	// GitHub keeps comments in the conversation and on the code apart, and the
	// number alone does not say which this is.
	err := react("issues")
	var unknown *surfacev1.NotThisAdapters
	if errors.As(err, &unknown) {
		return react("pulls")
	}
	return err
}
