package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// The lowest role that sees all of a project's issues and comments. For a lower
// role, GitLab leaves out confidential issues and internal comments without
// saying so.
// https://docs.gitlab.com/user/project/issues/confidential_issues/#who-can-see-confidential-issues
const Planner = 15

// The lowest role that can push to the repository.
// https://docs.gitlab.com/user/permissions/#repository
const Developer = 30

type Account struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

// The user the token belongs to.
func (c *Client) User(ctx context.Context) (int64, error) {
	var user struct {
		ID int64 `json:"id"`
	}
	if err := c.get(ctx, "/user", nil, &user); err != nil {
		return 0, err
	}
	return user.ID, nil
}

// A user's role on a project, including an inherited one. It is 0 if the user is
// not a member.
// https://docs.gitlab.com/api/project_members/#retrieve-a-member-of-a-project
func (c *Client) Role(ctx context.Context, project string, user int64) (int, error) {
	var member struct {
		Level int `json:"access_level"`
	}
	err := c.get(ctx, fmt.Sprintf("/projects/%s/members/all/%d", url.PathEscape(project), user), nil, &member)
	var none *surfacev1.NotThisAdapters
	if err != nil && !errors.As(err, &none) {
		return 0, err
	}
	return member.Level, nil
}

// Whether GitLab says that an account is a person's, not a bot's, a service
// account's or an access token's.
// https://docs.gitlab.com/api/users/#retrieve-a-single-user
func (c *Client) IsPerson(ctx context.Context, user int64) (bool, error) {
	var account struct {
		Bot *bool `json:"bot"`
	}
	err := c.get(ctx, fmt.Sprintf("/users/%d", user), nil, &account)
	var unknown *surfacev1.NotThisAdapters
	if err != nil && !errors.As(err, &unknown) {
		return false, err
	}
	return account.Bot != nil && !*account.Bot, nil
}
