package gitlab

import (
	"context"
	"net/http"
	"slices"
)

const eyes = "eyes"

// GitLab refuses the same reaction from the same user twice.
// https://docs.gitlab.com/api/emoji_reactions/
func (c *Client) ReactWithEyes(ctx context.Context, project string, iid int, user int64) error {
	path := mergeRequestOf(project, iid) + "/award_emoji"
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
