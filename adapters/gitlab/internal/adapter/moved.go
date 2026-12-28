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

// A finding keeps one thread, so the thread an earlier review opened stays where
// it is and is told where the code went, once for the head reviewed.
func (v visible) unmoved(findings []surfacev1.Finding, head surfacev1.Revision, marker string) []surfacev1.Finding {
	told := layout.MovedMarker(head)
	return slices.DeleteFunc(slices.Clone(findings), func(finding surfacev1.Finding) bool {
		thread, threaded := v.threads[finding.ID]
		return finding.MovedFrom == nil || !threaded || strings.Contains(thread.Body, marker) ||
			slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, told) })
	})
}

// Adds what it drafts to drafted, by finding. A reply leaves its thread
// resolved or open as it was.
func (a *Adapter) draftMoves(ctx context.Context, unmoved []surfacev1.Finding, head surfacev1.Revision, before visible, drafted map[string]string, marker string) error {
	host := layout.GitLab.On(layout.Host{LinkTo: a.link, Reviewed: head})
	for _, finding := range unmoved {
		if _, already := drafted[finding.ID]; already {
			continue
		}
		// TODO(post-#133): a finding with reopen gets this one reply, saying whether its thread was reopened.
		body := layout.Moved(finding, false, host) + "\n\n" + marker + "\n" + layout.MovedMarker(head) + "\n" + layout.ThreadMarker(finding.ID)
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
