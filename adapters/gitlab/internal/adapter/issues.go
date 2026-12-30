package adapter

import (
	"context"
	"errors"
	"fmt"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// What the token's user may not read is left out of the review, and the log says
// why. A comment counts for as much as its author's role on the project, so none
// is read where that cannot be. Also returns the user's role.
func (a *Adapter) mayRead(ctx context.Context, project string, user int64) (surfacev1.CapabilitiesReads, int, error) {
	yes := true
	role, err := a.host.Role(ctx, project, user)
	var refused *surfacev1.NotPermitted
	switch {
	case errors.As(err, &refused):
		fmt.Fprintf(a.log, "panel-gitlab: the token may not read who is a member of the project, so the review goes without the comments on the merge request and the issues it closes: %s\n", refused.Message)
		return surfacev1.CapabilitiesReads{}, 0, nil
	case err != nil:
		return surfacev1.CapabilitiesReads{}, 0, asRead(err)
	case role < gitlab.Planner:
		fmt.Fprintln(a.log, "panel-gitlab: the token's user has less than the Planner role on the project, and GitLab does not show it every issue, so the review goes without the issues the merge request closes")
		return surfacev1.CapabilitiesReads{Discussion: &yes}, role, nil
	}
	return surfacev1.CapabilitiesReads{Issues: &yes, Discussion: &yes}, role, nil
}

func (a *Adapter) issues(ctx context.Context) ([]surfacev1.Issue, error) {
	closing, err := a.host.ClosingIssues(ctx, a.project, a.iid)
	if err != nil {
		return nil, asRead(err)
	}
	restricted := false
	if len(closing) > 0 && !a.options.IncludeConfidential {
		if restricted, err = a.host.IssuesRestricted(ctx, a.project); err != nil {
			return nil, asRead(err)
		}
	}
	var issues []surfacev1.Issue
	var confidential, elsewhere, membersOnly, external int
	for _, issue := range closing {
		switch {
		case issue.External:
			external++
		// A finding may quote an issue, and everyone who can read the merge request
		// can read the finding. GitLab does not say who can read another project.
		case issue.Confidential && !a.options.IncludeConfidential:
			confidential++
			continue
		case issue.Elsewhere && !a.options.IncludeConfidential:
			elsewhere++
			continue
		case restricted:
			membersOnly++
			continue
		}
		issues = append(issues, issue.Issue)
	}
	// Only counts are logged, because the log's readers may not be allowed to see
	// the issues.
	if confidential > 0 {
		fmt.Fprintf(a.log, "panel-gitlab: left out %d issue(s) the merge request closes that GitLab marks confidential, or does not say are not; --include-confidential takes them in\n", confidential)
	}
	if elsewhere > 0 {
		fmt.Fprintf(a.log, "panel-gitlab: left out %d issue(s) the merge request closes in another project, which not every reader of this one may see; --include-confidential takes them in\n", elsewhere)
	}
	if membersOnly > 0 {
		fmt.Fprintf(a.log, "panel-gitlab: left out %d issue(s) the merge request closes, because not everyone who can read the project's merge requests can read its issues; --include-confidential takes them in\n", membersOnly)
	}
	if external > 0 {
		fmt.Fprintf(a.log, "panel-gitlab: %d issue(s) the merge request closes are in an external tracker, so the review has their names and titles without their text\n", external)
	}
	return issues, nil
}
