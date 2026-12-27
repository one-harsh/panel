package adapter

import (
	"context"
	"fmt"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) discussion(ctx context.Context, head surfacev1.Revision) ([]surfacev1.Comment, error) {
	said, err := a.host.Comments(ctx, a.project, a.iid, head)
	if err != nil {
		return nil, asRead(err)
	}
	var comments []surfacev1.Comment
	internal := 0
	for _, each := range said {
		switch {
		case each.By.ID == a.user:
			continue
		// A finding may quote a comment, and everyone who can read the merge
		// request can read the finding.
		case each.Internal && !a.options.IncludeConfidential:
			internal++
			continue
		}
		if each.Role, err = a.role(ctx, each.By); err != nil {
			return nil, asRead(err)
		}
		comments = append(comments, each.Comment)
	}
	if internal > 0 {
		fmt.Fprintf(a.log, "panel-gitlab: left out %d comment(s) that GitLab marks internal, or does not say are not; --include-confidential takes them in\n", internal)
	}
	return comments, nil
}
