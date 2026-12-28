package adapter

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) profile(head surfacev1.Revision) layout.Profile {
	return layout.GitLab.On(layout.Host{LinkTo: a.link, Reviewed: head})
}

// A finding keeps one thread, so the thread an earlier review opened stays where
// it is and is told where the code went, once for the head reviewed. Returns the
// findings told alone, and those told in the reply that reopens their thread.
func (v visible) unmoved(findings, reopening []surfacev1.Finding, head surfacev1.Revision, marker string) (alone []surfacev1.Finding, withReopen map[string]bool) {
	withReopen = map[string]bool{}
	for _, finding := range findings {
		thread, threaded := v.threads[finding.ID]
		switch {
		case finding.MovedFrom == nil || !threaded || strings.Contains(thread.Body, marker) || repliedWith(thread, layout.MovedMarker(head)):
		case slices.ContainsFunc(reopening, func(due surfacev1.Finding) bool { return due.ID == finding.ID }):
			withReopen[finding.ID] = true
		default:
			alone = append(alone, finding)
		}
	}
	return alone, withReopen
}

// Adds what it drafts to drafted, by finding. A reply leaves its thread
// resolved or open as it was.
func (a *Adapter) draftMoves(ctx context.Context, unmoved []surfacev1.Finding, head surfacev1.Revision, before visible, drafted map[string]string, marker string) error {
	for _, finding := range unmoved {
		if _, already := drafted[finding.ID]; already {
			continue
		}
		body := layout.Moved(finding, false, a.profile(head)) + "\n\n" + marker + "\n" + layout.MovedMarker(head) + "\n" + layout.ThreadMarker(finding.ID)
		thread := before.threads[finding.ID]
		err := a.host.AddReply(ctx, a.project, a.iid, thread.ID, body, thread.Resolved)
		if refused(err) {
			fmt.Fprintf(a.log, "panel-gitlab: GitLab refused the reply telling the thread of finding %s where its code moved: %s\n", finding.ID, transport.Said(err))
			continue
		}
		if err != nil {
			return err
		}
		drafted[finding.ID] = body
	}
	return nil
}
