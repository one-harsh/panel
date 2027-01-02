package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"slices"
)

const eyes = "eyes"

func (c *Client) ReactWithEyes(ctx context.Context, project string, iid int, user int64) error {
	return c.react(ctx, mergeRequestOf(project, iid)+"/award_emoji", user)
}

// https://docs.gitlab.com/api/emoji_reactions/#add-reactions-to-comments
func (c *Client) ReactToCommentWithEyes(ctx context.Context, project string, iid int, note, user int64) error {
	return c.react(ctx, fmt.Sprintf("%s/notes/%d/award_emoji", mergeRequestOf(project, iid), note), user)
}

// GitLab refuses the same reaction from the same user twice.
// https://docs.gitlab.com/api/emoji_reactions/
func (c *Client) react(ctx context.Context, path string, user int64) error {
	type reaction struct {
		Name string  `json:"name"`
		User Account `json:"user"`
	}
	given, err := list[reaction](ctx, c, path)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(given, func(r reaction) bool { return r.Name == eyes && r.User.ID == user }) {
		return nil
	}
	return c.write(ctx, http.MethodPost, path, map[string]string{"name": eyes}, nil)
}
