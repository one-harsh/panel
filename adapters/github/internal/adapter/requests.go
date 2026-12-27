package adapter

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	approval = "approval"
	request  = "request for changes"
)

var withdrawals = map[string]string{
	approval: "Panel's latest review does not approve this change.",
	request:  "Panel's latest review does not request changes.",
}

// The adapter is not told what the repository's rules enable, so this is true
// whatever they are.
const cannotRequest = "Panel can't request changes on this pull request, because its App isn't allowed to take a request back."

func leftStanding(what string) string {
	return "Panel could not take back its earlier " + what + ", so someone who may dismiss reviews has to dismiss it."
}

func approves(review github.Review) bool { return review.Approves }

func requestsChanges(review github.Review) bool { return review.RequestsChanges }

// What the review says of a branch whose rules do not let Panel withdraw. They
// can have changed since Panel approved or made a request.
func (a *Adapter) noticeOf(outcome surfacev1.Outcome, before []github.Review) string {
	if !a.cannotWithdraw {
		return ""
	}
	var notices []string
	approvable := outcome == surfacev1.OutcomeApprovableClean || outcome == surfacev1.OutcomeApprovableWithAdvisories
	if !approvable && slices.ContainsFunc(before, approves) {
		notices = append(notices, leftStanding(approval))
	}
	switch {
	case outcome == surfacev1.OutcomeBlocked:
		notices = append(notices, cannotRequest)
	case slices.ContainsFunc(before, requestsChanges):
		notices = append(notices, leftStanding(request))
	}
	return strings.Join(notices, "\n\n")
}

// Whether an approval, and a request for changes, would count towards merging
// and could be taken back.
func (a *Adapter) reviewsCount(ctx context.Context, pr github.PullRequest) (approve, requestChanges bool, err error) {
	// GitHub does not let an author approve their own pull request. Its
	// documentation does not say whether they can request changes on it, and a
	// refusal would lose the whole review.
	if pr.Own {
		fmt.Fprintln(a.log, "panel-github: the App opened this pull request itself, so Panel neither approves it nor requests changes on it")
		return false, false, nil
	}
	if !a.access.Request {
		fmt.Fprintln(a.log, "panel-github: the App's installation cannot write contents, without which GitHub does not count its reviews towards merging, so Panel neither approves nor requests changes")
		return false, false, nil
	}
	rules, err := a.host.TargetRules(ctx, pr)
	if err != nil {
		return false, false, err
	}
	if rules.RulesetsRefused != "" {
		fmt.Fprintf(a.log, "panel-github: GitHub does not say which rulesets cover the target branch, so only its classic protection counts: %s\n", rules.RulesetsRefused)
	}
	switch {
	case !rules.RequirePullRequest:
		fmt.Fprintln(a.log, "panel-github: the target branch does not require a pull request, so a review would not count towards merging, and Panel neither approves nor requests changes")
	case !rules.AllowDismissing:
		a.cannotWithdraw = true
		fmt.Fprintln(a.log, "panel-github: the target branch's rules do not let the App dismiss reviews, so it could not take back an approval or a request for changes, and Panel makes neither")
	case !rules.RequireApproval:
		fmt.Fprintln(a.log, "panel-github: the target branch requires no approval, so one would not count towards merging, and Panel gives none")
	}
	requestChanges = rules.RequirePullRequest && rules.AllowDismissing
	return requestChanges && rules.RequireApproval, requestChanges, nil
}

// GitHub does not say that a later comment ends an approval or a request, nor
// that dismissing the latest one leaves an earlier one without effect, so every
// one still standing is dismissed.
func (a *Adapter) withdraw(ctx context.Context, actions surfacev1.Actions, posted github.Review, before []github.Review) error {
	var failed []error
	var left []string
	for _, review := range before {
		var what string
		switch {
		case review.Approves && !actions.Approve && !a.cannotWithdraw:
			what = approval
		case review.RequestsChanges && actions.RequestChanges == surfacev1.ActionsRequestChangesWithdraw:
			what = request
		default:
			continue
		}
		err := a.host.Dismiss(ctx, a.number, review.ID, withdrawals[what])
		if err == nil {
			continue
		}
		failed = append(failed, err)
		notice := leftStanding(what)
		if !surfacev1.Retryable(err) && !slices.Contains(left, notice) && !strings.Contains(posted.Body, notice) {
			left = append(left, notice)
		}
	}
	if len(left) > 0 {
		if err := a.host.EditReview(ctx, a.number, posted.ID, strings.Join(append(left, posted.Body), "\n\n")); err != nil {
			failed = append(failed, err)
		}
	}
	if len(failed) > 0 {
		return notFinished("dismissing Panel's earlier reviews: ", failed...)
	}
	return nil
}
