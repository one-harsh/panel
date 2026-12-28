package adapter

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Every review lists all the findings its change has closed, so a thread that
// already has Panel's reply on its closing is skipped, even if a person
// reopened it.
func (v visible) untold(closed []surfacev1.ClosedFinding) []surfacev1.ClosedFinding {
	return slices.DeleteFunc(slices.Clone(closed), func(finding surfacev1.ClosedFinding) bool {
		thread, threaded := v.threads[finding.ID]
		return !threaded || !layout.NeedsReply(finding) || toldClosed(thread)
	})
}

// As with findings, a risk's thread is told only once that it closed.
func (v visible) untoldRisks(closed []surfacev1.ClosedRisk) []surfacev1.ClosedRisk {
	return slices.DeleteFunc(slices.Clone(closed), func(risk surfacev1.ClosedRisk) bool {
		thread, threaded := v.threads[risk.ID]
		return !threaded || !layout.RiskNeedsReply(risk) || toldClosed(thread)
	})
}

func toldClosed(thread gitlab.Discussion) bool {
	return slices.ContainsFunc(thread.Replies, func(reply string) bool {
		_, tells := heldIn(reply)
		return tells && !strings.Contains(reply, reopenedPrefix) && !layout.TellsMove(reply)
	})
}

// Panel never resolves an accepted finding's thread, so that the accepted issue
// stays in view. A reply that did not ask for it resolved would reopen one that
// its author resolved.
func leavesResolved(finding surfacev1.ClosedFinding, thread gitlab.Discussion) bool {
	return finding.Cause != surfacev1.ClosedFindingCauseAccepted || thread.Resolved
}

type reply struct {
	id, body string
	resolve  bool
}

func closingReplies(untold []surfacev1.ClosedFinding, open []surfacev1.Finding, before visible, marker string) []reply {
	var replies []reply
	for _, finding := range untold {
		body := layout.Closed(finding, open, layout.GitLab) + "\n\n" + marker + "\n" + layout.ThreadMarker(finding.ID)
		replies = append(replies, reply{finding.ID, body, leavesResolved(finding, before.threads[finding.ID])})
	}
	return replies
}

func closingRiskReplies(untold []surfacev1.ClosedRisk, marker string) []reply {
	var replies []reply
	for _, risk := range untold {
		body := layout.ClosedRisk(risk, layout.GitLab) + "\n\n" + marker + "\n" + layout.RiskMarker(risk.ID)
		replies = append(replies, reply{risk.ID, body, true})
	}
	return replies
}

// Returns the findings and risks whose reply GitLab refused.
func (a *Adapter) draftReplies(ctx context.Context, replies []reply, before visible, drafted map[string]string) ([]string, error) {
	var refusedFor []string
	for _, each := range replies {
		if _, already := drafted[each.id]; already {
			continue
		}
		err := a.host.AddReply(ctx, a.project, a.iid, before.threads[each.id].ID, each.body, each.resolve)
		if refused(err) {
			fmt.Fprintf(a.log, "panel-gitlab: GitLab refused the reply on the thread of %s: %s\n", each.id, transport.Said(err))
			refusedFor = append(refusedFor, each.id)
			continue
		}
		if err != nil {
			return nil, err
		}
		drafted[each.id] = each.body
	}
	return refusedFor, nil
}

// GitLab can drop a reply as it publishes it, or fail after posting one and
// before resolving its thread.
func (a *Adapter) finishClosing(ctx context.Context, review surfacev1.Publication, now visible, marker string) error {
	var resolving []string
	for _, finding := range review.Closed {
		if thread := now.threads[finding.ID]; repliedWith(thread, marker) && !thread.Resolved && leavesResolved(finding, thread) {
			resolving = append(resolving, thread.ID)
		}
	}
	for _, risk := range review.ClosedRisks {
		if thread := now.threads[risk.ID]; repliedWith(thread, marker) && !thread.Resolved {
			resolving = append(resolving, thread.ID)
		}
	}
	for _, thread := range resolving {
		if err := a.host.Resolve(ctx, a.project, a.iid, thread); err != nil {
			return err
		}
	}
	var untold, untoldRisks []string
	for _, finding := range now.untold(review.Closed) {
		untold = append(untold, finding.ID)
	}
	for _, risk := range now.untoldRisks(review.ClosedRisks) {
		untoldRisks = append(untoldRisks, risk.ID)
	}
	if err := notShown("closed findings", untold, now.refused); err != nil {
		return err
	}
	return notShown("closed risks", untoldRisks, now.refused)
}

func repliedWith(thread gitlab.Discussion, marker string) bool {
	return slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, marker) })
}

func notShown(what string, untold, refused []string) error {
	if len(untold) == 0 {
		return nil
	}
	// A reply GitLab refused is refused again, so trying again cannot finish.
	refusedOne := slices.ContainsFunc(untold, func(id string) bool { return slices.Contains(refused, id) })
	return &surfacev1.CouldNotRead{Retryable: !refusedOne,
		Message: "GitLab does not show Panel's reply on the threads of these " + what + ": " + strings.Join(untold, ", ")}
}
