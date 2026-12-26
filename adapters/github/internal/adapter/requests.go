package adapter

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const withdrawal = "Panel's latest review does not request changes."

// The adapter is not told what the repository's rules enable, so this is true
// whatever they are.
const cannotRequest = "Panel can't request changes on this pull request, because its App isn't allowed to take a request back."

const leftStanding = "Panel could not take back its earlier request for changes, so someone who may dismiss reviews has to dismiss it."

func requestsChanges(review github.Review) bool { return review.RequestsChanges }

// What the review says of a branch whose rules do not let Panel withdraw. They
// can have changed since Panel made a request.
func (a *Adapter) noticeOf(outcome surfacev1.Outcome, before []github.Review) string {
	switch {
	case !a.cannotWithdraw:
		return ""
	case outcome == surfacev1.OutcomeBlocked:
		return cannotRequest
	case slices.ContainsFunc(before, requestsChanges):
		return leftStanding
	}
	return ""
}

func (a *Adapter) requestsTakeEffect(ctx context.Context, pr github.PullRequest) (bool, error) {
	// GitHub does not let an author approve their own pull request. Its
	// documentation does not say whether they can request changes on it, and a
	// refusal would lose the whole review.
	if pr.Own {
		fmt.Fprintln(a.log, "panel-github: the App opened this pull request itself, so Panel does not request changes on it")
		return false, nil
	}
	if !a.access.Request {
		fmt.Fprintln(a.log, "panel-github: the App's installation cannot write contents, without which GitHub does not count its reviews towards merging, so Panel does not request changes")
		return false, nil
	}
	rules, err := a.host.TargetRules(ctx, pr)
	if err != nil {
		return false, err
	}
	if rules.RulesetsRefused != "" {
		fmt.Fprintf(a.log, "panel-github: GitHub does not say which rulesets cover the target branch, so only its classic protection counts: %s\n", rules.RulesetsRefused)
	}
	if !rules.RequirePullRequest {
		fmt.Fprintln(a.log, "panel-github: the target branch does not require a pull request, so a request for changes would not hold up merging, and Panel makes none")
	}
	if rules.RequirePullRequest && !rules.AllowDismissing {
		a.cannotWithdraw = true
		fmt.Fprintln(a.log, "panel-github: the target branch's rules do not let the App dismiss reviews, so it could not take a request for changes back, and Panel makes none")
	}
	return rules.RequirePullRequest && rules.AllowDismissing, nil
}

// Every blocked review leaves a request of its own. Only the latest holds up
// merging, but each goes on saying that changes are requested until dismissed.
func (a *Adapter) withdrawRequests(ctx context.Context, actions surfacev1.Actions, posted github.Review, before []github.Review) error {
	if actions.RequestChanges != surfacev1.ActionsRequestChangesWithdraw {
		return nil
	}
	var failed []error
	for _, review := range before {
		if !review.RequestsChanges {
			continue
		}
		if err := a.host.Dismiss(ctx, a.number, review.ID, withdrawal); err != nil {
			failed = append(failed, err)
		}
	}
	refused := slices.ContainsFunc(failed, func(err error) bool { return !surfacev1.Retryable(err) })
	if refused && !strings.Contains(posted.Body, leftStanding) {
		if err := a.host.EditReview(ctx, a.number, posted.ID, leftStanding+"\n\n"+posted.Body); err != nil {
			failed = append(failed, err)
		}
	}
	if len(failed) > 0 {
		return notFinished("withdrawing Panel's request for changes: ", failed...)
	}
	return nil
}
