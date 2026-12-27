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
			return tells
		})
	})
}

// Panel never resolves an accepted finding's thread, so that the accepted issue
// stays in view. A reply that did not ask for it resolved would reopen one that
// its author resolved.
func leavesResolved(finding surfacev1.ClosedFinding, thread gitlab.Discussion) bool {
	return finding.Cause != surfacev1.ClosedFindingCauseAccepted || thread.Resolved
}

func (a *Adapter) draftReplies(ctx context.Context, untold []surfacev1.ClosedFinding, open []surfacev1.Finding, before visible, drafted map[string]string, marker string) error {
	for _, finding := range untold {
		if _, already := drafted[finding.ID]; already {
			continue
		}
		body := layout.Closed(finding, open, layout.GitLab) + "\n\n" + marker + "\n" + layout.ThreadMarker(finding.ID)
		thread := before.threads[finding.ID]
		err := a.host.AddReply(ctx, a.project, a.iid, thread.ID, body, leavesResolved(finding, thread))
		if refused(err) {
			fmt.Fprintf(a.log, "panel-gitlab: GitLab refused the reply on the thread of finding %s: %s\n", finding.ID, transport.Said(err))
			continue
		}
		if err != nil {
			return err
		}
		drafted[finding.ID] = body
	}
	return nil
}

// GitLab can drop a reply as it publishes it, or fail after posting one and
// before resolving its thread.
func (a *Adapter) finishClosing(ctx context.Context, closed []surfacev1.ClosedFinding, now visible, marker string) error {
	for _, finding := range closed {
		thread := now.threads[finding.ID]
		replied := slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, marker) })
		if !replied || thread.Resolved || !leavesResolved(finding, thread) {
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
	if len(untold) > 0 {
		return &surfacev1.CouldNotRead{Retryable: true, Message: "GitLab does not show Panel's reply on the threads of these closed findings: " + strings.Join(untold, ", ")}
	}
	return nil
}
