package adapter

import (
	"context"
	"errors"
	"fmt"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) discussion(ctx context.Context, head surfacev1.Revision) ([]surfacev1.Comment, error) {
	said, err := a.host.Comments(ctx, a.project, a.iid, head)
	if err != nil {
		return nil, asRead(err)
	}
	var comments []surfacev1.Comment
	internal, unknown := 0, 0
	refusedFor := map[int64]bool{}
	for _, each := range said {
		switch {
		case each.By.ID == a.user:
			continue
		// A finding may quote a comment, and everyone who can read the merge
		// request can read the finding.
		case each.Internal && !a.options.IncludeConfidential:
			internal++
			continue
		case refusedFor[each.By.ID]:
			unknown++
			continue
		}
		each.Role, err = a.role(ctx, each.By)
		// A comment counts for as much as its writer's role, so a writer the
		// token may not ask about is left out, and only that writer: anyone can
		// comment, and one private profile must not take the others' comments.
		var refused *surfacev1.NotPermitted
		if errors.As(err, &refused) {
			refusedFor[each.By.ID] = true
			unknown++
			continue
		}
		if err != nil {
			return nil, asRead(err)
		}
		comments = append(comments, each.Comment)
	}
	if internal > 0 {
		fmt.Fprintf(a.log, "panel-gitlab: left out %d comment(s) that GitLab marks internal, or does not say are not; --include-confidential takes them in\n", internal)
	}
	if unknown > 0 {
		fmt.Fprintf(a.log, "panel-gitlab: left out %d comment(s) whose writers the token may not ask about\n", unknown)
	}
	return comments, nil
}
