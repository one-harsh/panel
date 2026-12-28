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
// already has Panel's reply is skipped, even if a person reopened it.
func (v visible) untold(closed []surfacev1.ClosedFinding) []surfacev1.ClosedFinding {
	return slices.DeleteFunc(slices.Clone(closed), func(finding surfacev1.ClosedFinding) bool {
		thread, threaded := v.threads[finding.ID]
		return !threaded || !layout.NeedsReply(finding) || slices.ContainsFunc(thread.Replies, func(reply string) bool {
			_, tells := layout.FindingOf(reply)
			return tells && !strings.Contains(reply, reopenedPrefix)
		})
	})
}

// Panel never resolves an accepted finding's thread, so that the accepted issue
// stays in view. A reply that did not ask for it resolved would reopen one that
// its author resolved.
func leavesResolved(finding surfacev1.ClosedFinding, thread gitlab.Discussion) bool {
	return finding.Cause != surfacev1.ClosedFindingCauseAccepted || thread.Resolved
}

type reply struct {
	finding, body string
	resolve       bool
}

func closingReplies(untold []surfacev1.ClosedFinding, open []surfacev1.Finding, before visible, marker string) []reply {
	var replies []reply
	for _, finding := range untold {
		body := layout.Closed(finding, open, layout.GitLab) + "\n\n" + marker + "\n" + layout.ThreadMarker(finding.ID)
		replies = append(replies, reply{finding.ID, body, leavesResolved(finding, before.threads[finding.ID])})
	}
	return replies
}

// Returns the findings whose reply GitLab refused.
func (a *Adapter) draftReplies(ctx context.Context, replies []reply, before visible, drafted map[string]string) ([]string, error) {
	var refusedFor []string
	for _, each := range replies {
		if _, already := drafted[each.finding]; already {
			continue
		}
		err := a.host.AddReply(ctx, a.project, a.iid, before.threads[each.finding].ID, each.body, each.resolve)
		if refused(err) {
			fmt.Fprintf(a.log, "panel-gitlab: GitLab refused the reply on the thread of finding %s: %s\n", each.finding, transport.Said(err))
			refusedFor = append(refusedFor, each.finding)
			continue
		}
		if err != nil {
			return nil, err
		}
		drafted[each.finding] = each.body
	}
	return refusedFor, nil
}

// GitLab can drop a reply as it publishes it, or fail after posting one and
// before resolving its thread.
func (a *Adapter) finishClosing(ctx context.Context, closed []surfacev1.ClosedFinding, now visible, marker string) error {
	for _, finding := range closed {
		thread := now.threads[finding.ID]
		if !repliedWith(thread, marker) || thread.Resolved || !leavesResolved(finding, thread) {
			continue
		}
		if err := a.host.Resolve(ctx, a.project, a.iid, thread.ID); err != nil {
			return err
		}
	}
	var untold []string
	for _, finding := range now.untold(closed) {
		untold = append(untold, finding.ID)
	}
	return notShown("closed", untold, now.refused)
}

func repliedWith(thread gitlab.Discussion, marker string) bool {
	return slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, marker) })
}

func notShown(findings string, untold, refused []string) error {
	if len(untold) == 0 {
		return nil
	}
	// A reply GitLab refused is refused again, so trying again cannot finish.
	refusedOne := slices.ContainsFunc(untold, func(finding string) bool { return slices.Contains(refused, finding) })
	return &surfacev1.CouldNotRead{Retryable: !refusedOne,
		Message: "GitLab does not show Panel's reply on the threads of these " + findings + " findings: " + strings.Join(untold, ", ")}
}
