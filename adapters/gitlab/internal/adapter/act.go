package adapter

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Whether an approval, and a request for changes, would affect merging. GitLab
// lets an account take back whatever it may give.
func (a *Adapter) reviewsCount(ctx context.Context, mr gitlab.MergeRequest, role int) (approve, request bool, err error) {
	switch {
	case role < gitlab.Developer:
		fmt.Fprintln(a.log, "panel-gitlab: the token's user has less than the Developer role on the project, so Panel neither approves nor requests changes")
		return false, false, nil
	case mr.Author == a.user:
		fmt.Fprintln(a.log, "panel-gitlab: the token's user opened this merge request, so Panel neither approves it nor requests changes on it")
		return false, false, nil
	}
	approvals, err := a.host.Approvals(ctx, a.project, a.iid)
	if denied(err) {
		fmt.Fprintf(a.log, "panel-gitlab: the token may not read the merge request's approvals, so Panel neither approves nor requests changes: %s\n", transport.Said(err))
		return false, false, nil
	}
	if err != nil {
		return false, false, asRead(err)
	}
	a.approved = approvals.Given
	if !approvals.MayGive && !approvals.Given {
		fmt.Fprintln(a.log, "panel-gitlab: GitLab does not let the token's user approve this merge request, so Panel neither approves nor requests changes")
		return false, false, nil
	}
	switch {
	case approvals.Required == 0:
		fmt.Fprintln(a.log, "panel-gitlab: the merge request requires no approval, so one would not count towards merging, and Panel gives none")
	case approvals.NeedsPassword:
		fmt.Fprintln(a.log, "panel-gitlab: the project asks people to sign in again to approve, which a token cannot do, so Panel gives no approval")
	default:
		approve = true
	}
	request, err = a.host.ChangeRequestsBlock(ctx, a.repository, a.iid)
	if refused(err) || denied(err) {
		fmt.Fprintf(a.log, "panel-gitlab: GitLab does not say whether a request for changes stops a merge, so Panel makes none: %s\n", transport.Said(err))
		return approve, false, nil
	}
	if err != nil {
		return false, false, asRead(err)
	}
	if !request {
		fmt.Fprintln(a.log, "panel-gitlab: a request for changes does not stop a merge on the project's plan, so Panel makes none")
	}
	return approve, request, nil
}

func denied(err error) bool {
	var refused *surfacev1.NotPermitted
	return errors.As(err, &refused)
}

// One action that fails does not keep the others from being taken.
func (a *Adapter) act(ctx context.Context, params surfacev1.PublishParams, summary int64) error {
	if !a.checks && !a.approved && !params.Actions.Approve && !changesRequest(params.Actions) {
		return nil
	}
	mr, err := a.host.MergeRequest(ctx, a.project, a.iid)
	if err != nil {
		return err
	}
	current := mr.Head == params.Change.Head
	if !current {
		fmt.Fprintf(a.log, "panel-gitlab: the merge request moved to %s, so Panel neither approves it, requests changes nor sets its check for %s\n", mr.Head, params.Change.Head)
	}
	var failed []error
	// What an earlier review did is taken back whatever the merge request's head is.
	if current || params.Actions.RequestChanges != surfacev1.ActionsRequestChangesSet {
		failed = append(failed, a.requestChanges(ctx, params.Actions.RequestChanges))
	}
	if current || !params.Actions.Approve {
		failed = append(failed, a.approve(ctx, params))
	}
	if current {
		failed = append(failed, a.setCheck(ctx, params, mr, summary))
	}
	failed = slices.DeleteFunc(failed, func(err error) bool { return err == nil })
	if len(failed) == 0 {
		return nil
	}
	messages := make([]string, len(failed))
	for i, err := range failed {
		messages[i] = transport.Said(err)
	}
	return &surfacev1.CouldNotPublish{Published: true, Retryable: slices.ContainsFunc(failed, surfacev1.Retryable), Message: strings.Join(messages, "; ")}
}

func changesRequest(actions surfacev1.Actions) bool {
	return actions.RequestChanges == surfacev1.ActionsRequestChangesSet || actions.RequestChanges == surfacev1.ActionsRequestChangesWithdraw
}

func (a *Adapter) approve(ctx context.Context, params surfacev1.PublishParams) error {
	if !params.Actions.Approve && !a.approved {
		return nil
	}
	// GitLab refuses a second approval, and may have removed the first since.
	now, err := a.host.Approvals(ctx, a.project, a.iid)
	if err != nil || now.Given == params.Actions.Approve {
		return err
	}
	if params.Actions.Approve {
		return a.host.Approve(ctx, a.project, a.iid, params.Change.Head)
	}
	return a.host.WithdrawApproval(ctx, a.project, a.iid)
}

func (a *Adapter) requestChanges(ctx context.Context, wanted surfacev1.ActionsRequestChanges) error {
	set := wanted == surfacev1.ActionsRequestChangesSet
	if !set && wanted != surfacev1.ActionsRequestChangesWithdraw {
		return nil
	}
	standing, err := a.host.HasRequestedChanges(ctx, a.repository, a.iid, a.user)
	// A request is not repeated: that would undo a person's bypass of it.
	if err != nil || standing == set {
		return err
	}
	if set {
		return a.host.RequestChanges(ctx, a.repository, a.iid)
	}
	return a.host.WithdrawChangeRequest(ctx, a.repository, a.iid)
}
