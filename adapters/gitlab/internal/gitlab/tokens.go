package gitlab

import "context"

const (
	ScopeAPI = "api"
	// The only scope of a fine-grained token, whose permissions are listed apart.
	ScopeGranular = "granular"
)

// GitLab lets every token read its own scopes, except a fine-grained one without
// the permission for it.
// https://docs.gitlab.com/api/personal_access_tokens/#self-inform
func (c *Client) Scopes(ctx context.Context) ([]string, error) {
	var token struct {
		Scopes []string `json:"scopes"`
	}
	err := c.get(ctx, "/personal_access_tokens/self", nil, &token)
	return token.Scopes, err
}
