package adapter

import (
	"context"
	"errors"
	"fmt"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const checkName = "Panel"

// Whether Panel's account may set a status that counts for this merge request.
func (a *Adapter) maySetCheck(mr gitlab.MergeRequest, role int) bool {
	switch {
	case mr.FromFork:
		fmt.Fprintln(a.log, "panel-gitlab: the merge request comes from a fork, where its pipelines run, so no check says whether the change is blocked")
		return false
	case role < gitlab.Developer:
		fmt.Fprintln(a.log, "panel-gitlab: the token's user has less than the Developer role on the project, which GitLab asks for to set a commit's status, so no check says whether the change is blocked")
		return false
	}
	return true
}

func (a *Adapter) setCheck(ctx context.Context, params surfacev1.PublishParams, summary int64) error {
	if !a.checks {
		return nil
	}
	mr, err := a.host.MergeRequest(ctx, a.project, a.iid)
	if err != nil {
		return err
	}
	if mr.Head != params.Change.Head {
		fmt.Fprintf(a.log, "panel-gitlab: the merge request moved to %s, so the check of %s is left as it is\n", mr.Head, params.Change.Head)
		return nil
	}
	shown, err := a.host.Status(ctx, a.project, checkName, mr.Pipeline)
	var refused *surfacev1.NotPermitted
	if errors.As(err, &refused) && params.Actions.Check == surfacev1.ActionsCheckNone {
		fmt.Fprintf(a.log, "panel-gitlab: the token may not read the commit's statuses, so an earlier failure of Panel's check may still stand: %s\n", refused.Message)
		return nil
	}
	if err != nil {
		return err
	}
	var state string
	switch params.Actions.Check {
	case surfacev1.ActionsCheckFailure:
		state = gitlab.StatusFailed
	case surfacev1.ActionsCheckSuccess:
		state = gitlab.StatusSuccess
	case surfacev1.ActionsCheckNone:
		// GitLab has no neutral status, so only a pass lifts Panel's earlier failure.
		if shown.State != gitlab.StatusFailed || shown.By != a.user {
			return nil
		}
		state = gitlab.StatusSuccess
	}
	if shown.State == state {
		return nil
	}
	link := fmt.Sprintf("%s/-/merge_requests/%d#note_%d", a.web, a.iid, summary)
	return a.host.SetStatus(ctx, a.project, checkName, mr.Pipeline, state, layout.Verdict(params.Review.Verdict.Outcome), link)
}
