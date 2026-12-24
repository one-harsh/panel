package adapter

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Checked at the start, so that a token that cannot post stops the review before
// it costs anything.
// TODO: work out what a fine-grained token may do from the permissions it lists.
func (a *Adapter) checkToken(ctx context.Context) error {
	scopes, err := a.host.Scopes(ctx)
	var refused *surfacev1.NotPermitted
	switch {
	case errors.As(err, &refused), err == nil && slices.Contains(scopes, gitlab.ScopeGranular):
		fmt.Fprintln(a.log, "panel-gitlab: the token is fine-grained, and its permissions were not checked; if it may not comment on the merge request, publishing the review fails")
		return nil
	case err != nil:
		return asRead(err)
	case !slices.Contains(scopes, gitlab.ScopeAPI):
		return &surfacev1.NotPermitted{Message: fmt.Sprintf(
			"the token needs the %s scope to post a review, and it has only: %s", gitlab.ScopeAPI, strings.Join(scopes, ", "))}
	}
	return nil
}
